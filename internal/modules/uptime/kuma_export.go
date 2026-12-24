package uptime

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

// kumaExportVersion is the Kuma version the export claims, so Kuma 1.x's
// Settings → Backup → Import reads it.
const kumaExportVersion = "1.23.16"

// export writes WeManageIt's monitors, notifications (Alerters), tags,
// proxies and Docker hosts as an Uptime Kuma 1.x backup. Kuma's own export
// (Backup.vue) writes version, notificationList and monitorList; its
// uploadBackup handler (server.js) also reads proxyList, which is written
// too. dockerHostList is for WeManageIt's import; Kuma ignores it. Secrets (monitor
// passwords, headers and bodies, Alerter tokens and webhook addresses,
// proxy passwords) are left out unless ?secrets=true; push tokens are
// never known to WeManageIt after creation and are always left out.
func (m *Module) export(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	withSecrets := r.URL.Query().Get("secrets") == "true" || r.URL.Query().Get("secrets") == "1"
	// Every alerter, monitor and proxy secret at once needs a recent
	// browser sign-in, as revealing a backup key does (audit 2026-11 L-14).
	if withSecrets && (m.StepUp == nil || !m.StepUp(w, r)) {
		if m.StepUp == nil {
			platform.Error(w, 403, "Exports with secrets are unavailable")
		}
		return
	}
	ctx := r.Context()
	monitors, err := m.load(ctx, "")
	if err != nil {
		platform.Error(w, 500, "Could not load monitors")
		return
	}
	sealed := map[string]string{}
	rows, err := m.DB.Query(ctx, `SELECT id::text,secrets FROM uptime_monitors`)
	if err != nil {
		platform.Error(w, 500, "Could not load monitors")
		return
	}
	for rows.Next() {
		var id, s string
		if rows.Scan(&id, &s) == nil {
			sealed[id] = s
		}
	}
	rows.Close()

	// Proxies, numbered from 1 as Kuma's IDs are.
	proxyIDs := map[string]int{}
	proxies := []map[string]any{}
	prows, err := m.DB.Query(ctx, `SELECT id::text,protocol,host,port,username,password,is_default,created_at FROM uptime_proxies ORDER BY created_at,name`)
	if err != nil {
		platform.Error(w, 500, "Could not load proxies")
		return
	}
	for prows.Next() {
		var id, protocol, host, user, pass string
		var port int
		var def bool
		var created time.Time
		if prows.Scan(&id, &protocol, &host, &port, &user, &pass, &def, &created) != nil {
			continue
		}
		n := len(proxies) + 1
		proxyIDs[id] = n
		// Kuma's uploadBackup saves each proxy for proxy.userId.
		p := map[string]any{"id": n, "userId": 1, "protocol": protocol, "host": host, "port": port, "auth": user != "", "username": user, "active": true, "default": def,
			"createdDate": created.UTC().Format("2006-01-02 15:04:05")}
		if withSecrets && pass != "" {
			if plain, err := m.Vault.Open(pass); err == nil {
				p["password"] = plain
			}
		}
		proxies = append(proxies, p)
	}
	prows.Close()

	// Alerters become notifications.
	kinds := map[string]alertKind{}
	var list []alertKind
	if m.call(ctx, platform.CurrentUser(r), "GET", "/api/alerters/kinds", nil, &list) == nil {
		for _, k := range list {
			kinds[k.Name] = k
		}
	}
	notifIDs := map[string]int{}
	notifications := []map[string]any{}
	skipped := []string{}
	arows, err := m.DB.Query(ctx, `SELECT id::text,name,kind,enabled,destination,uptime_default FROM alerters ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load Alerters")
		return
	}
	for arows.Next() {
		var id, name, kind, dest string
		var enabled, def bool
		if arows.Scan(&id, &name, &kind, &enabled, &dest, &def) != nil {
			continue
		}
		var d alerterDest
		if plain, _, err := alerts.OpenDestination(m.Vault, id, dest); err == nil {
			_ = json.Unmarshal([]byte(plain), &d)
		}
		cfg, ok := kumaNotificationConfig(name, kind, enabled, def, d, kinds, withSecrets)
		if !ok {
			skipped = append(skipped, "Alerter "+name+" ("+kind+")")
			continue
		}
		n := len(notifications) + 1
		notifIDs[id] = n
		raw, _ := json.Marshal(cfg)
		// As Kuma's notificationList event sends them (client.js).
		notifications = append(notifications, map[string]any{"id": n, "name": name, "config": string(raw), "active": enabled, "userId": 1, "isDefault": def})
	}
	arows.Close()

	// Monitors; WeManageIt-only types have no Kuma equivalent.
	monitorIDs := map[string]int{}
	for _, mon := range monitors {
		if kumaExportable(mon.Type) {
			monitorIDs[mon.ID] = len(monitorIDs) + 1
		}
	}
	envIDs := map[string]int{}
	dockerHosts := []map[string]any{}
	out := []map[string]any{}
	for _, mon := range monitors {
		n, ok := monitorIDs[mon.ID]
		if !ok {
			skipped = append(skipped, "Monitor "+mon.Name+" ("+mon.Type+")")
			continue
		}
		spec := map[string]any{}
		_ = json.Unmarshal(mon.Spec, &spec)
		if withSecrets {
			if secrets, err := m.openSecrets(sealed[mon.ID]); err == nil {
				mergeSecrets(spec, secrets)
			}
		}
		var s probe.Spec
		b, _ := json.Marshal(spec)
		_ = json.Unmarshal(b, &s)
		k := kumaMonitorJSON(mon, s)
		k["id"] = n
		if mon.ParentID != nil {
			k["parent"] = monitorIDs[*mon.ParentID]
		}
		if mon.ProxyID != nil {
			// toJSON names it proxyId; uploadBackup reads proxy_id.
			k["proxyId"] = proxyIDs[*mon.ProxyID]
			k["proxy_id"] = proxyIDs[*mon.ProxyID]
		}
		ids := map[string]bool{}
		for _, a := range mon.Alerters {
			if id, ok := notifIDs[a]; ok {
				ids[strconv.Itoa(id)] = true
			}
		}
		k["notificationIDList"] = ids
		tags := []map[string]any{}
		for _, t := range mon.Tags {
			tags = append(tags, map[string]any{"tag_id": t.ID, "monitor_id": n, "name": t.Name, "color": t.Color, "value": t.Value})
		}
		k["tags"] = tags
		if mon.Type == "docker" && mon.Resource != nil && mon.Resource.EnvironmentID != "" {
			env := mon.Resource.EnvironmentID
			if _, ok := envIDs[env]; !ok {
				var name string
				_ = m.DB.QueryRow(ctx, `SELECT name FROM environments WHERE id::text=$1`, env).Scan(&name)
				envIDs[env] = len(envIDs) + 1
				dockerHosts = append(dockerHosts, map[string]any{"id": envIDs[env], "name": name, "docker_daemon": "", "docker_type": "socket"})
			}
			k["docker_host"] = envIDs[env]
			if c, _ := k["docker_container"].(string); c == "" {
				k["docker_container"] = mon.Resource.Name
			}
		}
		out = append(out, k)
	}
	platform.Audit(m.DB, r, "uptime.export", map[bool]string{true: "with-secrets", false: "without-secrets"}[withSecrets], "success")
	w.Header().Set("Content-Disposition", `attachment; filename="wemanageit-uptime-`+m.now().UTC().Format("2006-01-02")+`.json"`)
	platform.JSON(w, 200, map[string]any{
		"version":          kumaExportVersion,
		"notificationList": notifications,
		"monitorList":      out,
		"proxyList":        proxies,
		"dockerHostList":   dockerHosts,
		"wemanageit":       map[string]any{"exportedAt": m.now().UTC(), "secrets": withSecrets, "skipped": skipped},
	})
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// kumaExportable says whether Kuma has the monitor type.
func kumaExportable(t string) bool {
	switch t {
	case TypeStack, TypeServer, TypeKubernetes, TypeSwarm, "system-service", "pm2", "oracledb", probe.TypeJourney, probe.TypeBrowserJourney:
		return false
	}
	return true
}

// kumaMonitorJSON writes a monitor as Kuma 1.x's monitor.toJSON() with its
// sensitive data.
func kumaMonitorJSON(mon Monitor, s probe.Spec) map[string]any {
	codes := s.AcceptedStatusCodes
	if len(codes) == 0 {
		codes = []string{"200-299"}
	}
	redirects := 10
	if s.MaxRedirects != nil {
		redirects = *s.MaxRedirects
	}
	method := s.Method
	if method == "" {
		method = "GET"
	}
	k := map[string]any{
		// toJSON sends active as a boolean, but uploadBackup starts a monitor
		// only when active === 1.
		"name": mon.Name, "description": mon.Description, "type": mon.Type, "active": boolInt(mon.Active), "interval": mon.IntervalSeconds,
		"retryInterval": mon.RetryIntervalSeconds, "maxretries": mon.MaxRetries, "resendInterval": mon.ResendEvery, "weight": mon.Weight,
		"upsideDown": s.UpsideDown, "timeout": float64(s.TimeoutMs) / 1000, "expiryNotification": mon.CertExpiry,
		"url": s.URL, "method": method, "hostname": s.Hostname, "port": s.Port, "keyword": s.Keyword, "invertKeyword": s.InvertKeyword,
		"ignoreTls": s.IgnoreTLS, "maxredirects": redirects, "accepted_statuscodes": codes, "cacheBust": s.CacheBust,
		"httpBodyEncoding": orDefault(s.BodyEncoding, "json"), "body": s.Body, "headers": "",
		"packetSize": max(s.PacketSize, 56), "dns_resolve_type": orDefault(s.DNSResolveType, "A"), "dns_resolve_server": orDefault(s.DNSResolveServer, "1.1.1.1"),
		"docker_container": s.Container, "databaseConnectionString": s.DatabaseConnectionString, "databaseQuery": s.DatabaseQuery,
		"jsonPath": s.JSONQuery, "jsonPathOperator": orDefault(s.JSONOperator, "=="), "expectedValue": s.ExpectedValue,
		"game": s.Game, "gamedigGivenPortOnly": s.GamedigGivenPortOnly, "remote_browser": nil, "pushToken": nil,
		"authMethod": nil, "basic_auth_user": "", "basic_auth_pass": "", "authDomain": "", "authWorkstation": "",
		"tlsCert": "", "tlsKey": "", "tlsCa": "", "oauth_client_id": "", "oauth_client_secret": "", "oauth_token_url": "", "oauth_scopes": "", "oauth_auth_method": "client_secret_basic",
	}
	if len(s.Headers) > 0 {
		b, _ := json.MarshalIndent(s.Headers, "", "  ")
		k["headers"] = string(b)
	}
	if s.IPFamily != "" {
		k["ipFamily"] = "ipv" + s.IPFamily
	}
	if a := s.Auth; a != nil {
		k["authMethod"] = a.Method
		k["basic_auth_user"], k["basic_auth_pass"] = a.Username, a.Password
		k["authDomain"], k["authWorkstation"] = a.Domain, a.Workstation
		k["tlsCert"], k["tlsKey"], k["tlsCa"] = a.TLSCert, a.TLSKey, a.TLSCA
		k["oauth_client_id"], k["oauth_client_secret"], k["oauth_token_url"], k["oauth_scopes"] = a.ClientID, a.ClientSecret, a.TokenURL, a.Scopes
		if a.ClientAuthMode != "" {
			k["oauth_auth_method"] = a.ClientAuthMode
		}
	}
	if s.PingCount > 0 {
		k["ping_count"] = s.PingCount
	}
	if s.PingPerRequestTimeout > 0 {
		k["ping_per_request_timeout"] = s.PingPerRequestTimeout / 1000
	}
	if len(s.Conditions) > 0 {
		list := []map[string]any{}
		for _, c := range s.Conditions {
			list = append(list, map[string]any{"type": "expression", "variable": c.Variable, "operator": kumaConditionOperator(c.Operator), "value": c.Value,
				"andOr": map[bool]string{true: "or", false: "and"}[c.Or]})
		}
		// toJSON sends conditions parsed (JSON.parse), as a list.
		k["conditions"] = list
	}
	if g := s.GRPC; g != nil {
		k["grpcUrl"], k["grpcEnableTls"], k["grpcServiceName"], k["grpcMethod"], k["grpcBody"] = g.URL, g.TLS, g.ServiceName, g.Method, g.Body
		if len(g.Metadata) > 0 {
			b, _ := json.Marshal(g.Metadata)
			k["grpcMetadata"] = string(b)
		}
	}
	if q := s.MQTT; q != nil {
		k["mqttTopic"], k["mqttUsername"], k["mqttPassword"], k["mqttSuccessMessage"] = q.Topic, q.Username, q.Password, q.SuccessMessage
		k["mqttCheckType"], k["mqttWebsocketPath"] = orDefault(q.CheckType, "keyword"), q.WebsocketPath
	}
	if f := s.Kafka; f != nil {
		k["kafkaProducerBrokers"], k["kafkaProducerTopic"], k["kafkaProducerMessage"] = f.Brokers, f.Topic, f.Message
		k["kafkaProducerSsl"], k["kafkaProducerAllowAutoTopicCreation"] = f.SSL, f.AllowAutoCreate
		k["kafkaProducerSaslOptions"] = map[string]any{"mechanism": orDefault(f.SASLMechanism, "None"), "username": f.SASLUsername, "password": f.SASLPassword}
	}
	if rd := s.Radius; rd != nil {
		k["radiusUsername"], k["radiusPassword"], k["radiusSecret"] = rd.Username, rd.Password, rd.Secret
		k["radiusCalledStationId"], k["radiusCallingStationId"] = rd.CalledStationID, rd.CallingStationID
	}
	if sn := s.SNMP; sn != nil {
		k["snmpVersion"], k["snmpOid"], k["radiusPassword"] = sn.Version, sn.OID, sn.Community
	}
	if rb := s.RabbitMQ; rb != nil {
		k["rabbitmqNodes"], k["rabbitmqUsername"], k["rabbitmqPassword"] = rb.Nodes, rb.Username, rb.Password
	}
	if s.SMTPSecurity != "" {
		k["smtpSecurity"] = map[string]string{"tls": "secure", "starttls": "starttls", "none": "nostarttls"}[s.SMTPSecurity]
	}
	if s.TailscaleHost != "" {
		k["hostname"] = s.TailscaleHost
	}
	return k
}

func kumaConditionOperator(op string) string {
	switch op {
	case "==":
		return "equals"
	case "!=":
		return "not_equals"
	case "<":
		return "lt"
	case "<=":
		return "lte"
	case ">":
		return "gt"
	case ">=":
		return "gte"
	}
	return op
}

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}
