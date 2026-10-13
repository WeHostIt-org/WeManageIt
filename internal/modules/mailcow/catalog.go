package mailcow

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"wemanageit/internal/platform"
)

// Kind is one kind of mailcow API object. Get is its read path below
// /api/v1/, with {for} replaced by the domain, mailbox or other value named
// by For. Add, Edit and Delete are its change paths (empty when mailcow
// has none). Key is the field that names an object in edit and delete
// items. Object kinds read one object (settings, status) rather than a
// list. Confirm kinds need the item typed again to delete it.
type Kind struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Group   string `json:"group"`
	Get     string `json:"get"`
	For     string `json:"for,omitempty"`
	Add     string `json:"add,omitempty"`
	Edit    string `json:"edit,omitempty"`
	Delete  string `json:"delete,omitempty"`
	Key     string `json:"key,omitempty"`
	Object  bool   `json:"object,omitempty"`
	Confirm bool   `json:"confirm,omitempty"`
}

// Kinds is every object mailcow's API (json_api.php) reads and changes.
var Kinds = []Kind{
	{ID: "domain", Title: "Domains", Group: "Mail setup", Get: "get/domain/all", Add: "add/domain", Edit: "edit/domain", Delete: "delete/domain", Key: "domain_name", Confirm: true},
	{ID: "domain-template", Title: "Domain templates", Group: "Mail setup", Get: "get/domain/template/all", Add: "add/domain/template", Edit: "edit/domain/template", Delete: "delete/domain/template", Key: "id"},
	{ID: "domain-footer", Title: "Domain footer", Group: "Mail setup", Get: "get/domain/{for}", For: "domain", Edit: "edit/domain/footer", Key: "domain_name", Object: true},
	{ID: "alias-domain", Title: "Alias domains", Group: "Mail setup", Get: "get/alias-domain/all", Add: "add/alias-domain", Edit: "edit/alias-domain", Delete: "delete/alias-domain", Key: "alias_domain"},
	{ID: "mailbox", Title: "Mailboxes", Group: "Mail setup", Get: "get/mailbox/all", Add: "add/mailbox", Edit: "edit/mailbox", Delete: "delete/mailbox", Key: "username", Confirm: true},
	{ID: "mailbox-template", Title: "Mailbox templates", Group: "Mail setup", Get: "get/mailbox/template/all", Add: "add/mailbox/template", Edit: "edit/mailbox/template", Delete: "delete/mailbox/template", Key: "id"},
	{ID: "alias", Title: "Aliases", Group: "Mail setup", Get: "get/alias/all", Add: "add/alias", Edit: "edit/alias", Delete: "delete/alias", Key: "id"},
	{ID: "time-limited-alias", Title: "Spam aliases", Group: "Mail setup", Get: "get/time_limited_aliases/{for}", For: "mailbox", Add: "add/time_limited_alias", Edit: "edit/time_limited_alias", Delete: "delete/time_limited_alias", Key: "address"},
	{ID: "resource", Title: "Resources", Group: "Mail setup", Get: "get/resource/all", Add: "add/resource", Edit: "edit/resource", Delete: "delete/resource", Key: "name"},
	{ID: "app-password", Title: "App passwords", Group: "Mail setup", Get: "get/app-passwd/all/{for}", For: "mailbox", Add: "add/app-passwd", Edit: "edit/app-passwd", Delete: "delete/app-passwd", Key: "id"},
	{ID: "sync-job", Title: "Sync jobs", Group: "Mail setup", Get: "get/syncjobs/all/no_log", Add: "add/syncjob", Edit: "edit/syncjob", Delete: "delete/syncjob", Key: "id"},
	{ID: "filter", Title: "Sieve filters", Group: "Mail setup", Get: "get/filters/all", Add: "add/filter", Edit: "edit/filter", Delete: "delete/filter", Key: "id"},
	{ID: "global-filter", Title: "Global Sieve filters", Group: "Mail setup", Get: "get/global_filters/all", Add: "add/global-filter", Object: true},
	{ID: "domain-admin", Title: "Domain administrators", Group: "Access", Get: "get/domain-admin/all", Add: "add/domain-admin", Edit: "edit/domain-admin", Delete: "delete/domain-admin", Key: "username"},
	{ID: "admin", Title: "Administrators", Group: "Access", Get: "get/admin/all", Add: "add/admin", Edit: "edit/admin", Delete: "delete/admin", Key: "username"},
	{ID: "oauth2-client", Title: "OAuth2 clients", Group: "Access", Get: "get/oauth2-client/all", Add: "add/oauth2-client", Edit: "edit/oauth2-client", Delete: "delete/oauth2-client", Key: "id"},
	{ID: "identity-provider", Title: "Identity provider", Group: "Access", Get: "get/identity-provider", Edit: "edit/identity-provider", Delete: "delete/identity-provider", Object: true},
	{ID: "password-policy", Title: "Password policy", Group: "Access", Get: "get/passwordpolicy", Edit: "edit/passwordpolicy", Object: true},
	{ID: "relayhost", Title: "Sender-dependent transports", Group: "Routing", Get: "get/relayhost/all", Add: "add/relayhost", Edit: "edit/relayhost", Delete: "delete/relayhost", Key: "id"},
	{ID: "transport", Title: "Transport maps", Group: "Routing", Get: "get/transport/all", Add: "add/transport", Edit: "edit/transport", Delete: "delete/transport", Key: "id"},
	{ID: "bcc", Title: "BCC maps", Group: "Routing", Get: "get/bcc/all", Add: "add/bcc", Edit: "edit/bcc", Delete: "delete/bcc", Key: "id"},
	{ID: "recipient-map", Title: "Recipient maps", Group: "Routing", Get: "get/recipient_map/all", Add: "add/recipient_map", Edit: "edit/recipient_map", Delete: "delete/recipient_map", Key: "id"},
	{ID: "tls-policy", Title: "TLS policy maps", Group: "Routing", Get: "get/tls-policy-map/all", Add: "add/tls-policy-map", Edit: "edit/tls-policy-map", Delete: "delete/tls-policy-map", Key: "id"},
	{ID: "fwdhost", Title: "Forwarding hosts", Group: "Routing", Get: "get/fwdhost/all", Add: "add/fwdhost", Edit: "edit/fwdhost", Delete: "delete/fwdhost", Key: "host"},
	{ID: "dkim", Title: "DKIM key", Group: "Security", Get: "get/dkim/{for}", For: "domain", Add: "add/dkim", Delete: "delete/dkim", Key: "domain", Object: true},
	{ID: "domain-allowlist", Title: "Domain allowlist", Group: "Security", Get: "get/policy_wl_domain/{for}", For: "domain", Add: "add/domain-policy", Delete: "delete/domain-policy", Key: "prefid"},
	{ID: "domain-blocklist", Title: "Domain blocklist", Group: "Security", Get: "get/policy_bl_domain/{for}", For: "domain", Add: "add/domain-policy", Delete: "delete/domain-policy", Key: "prefid"},
	{ID: "mailbox-allowlist", Title: "Mailbox allowlist", Group: "Security", Get: "get/policy_wl_mailbox/{for}", For: "mailbox", Add: "add/mailbox-policy", Delete: "delete/mailbox-policy", Key: "prefid"},
	{ID: "mailbox-blocklist", Title: "Mailbox blocklist", Group: "Security", Get: "get/policy_bl_mailbox/{for}", For: "mailbox", Add: "add/mailbox-policy", Delete: "delete/mailbox-policy", Key: "prefid"},
	{ID: "spam-score", Title: "Spam score", Group: "Security", Get: "get/spam-score/{for}", For: "mailbox", Edit: "edit/spam-score", Key: "username", Object: true},
	{ID: "domain-rate-limit", Title: "Domain rate limits", Group: "Security", Get: "get/rl-domain/all", Edit: "edit/rl-domain", Key: "domain"},
	{ID: "mailbox-rate-limit", Title: "Mailbox rate limits", Group: "Security", Get: "get/rl-mbox/all", Edit: "edit/rl-mbox", Key: "mailbox"},
	{ID: "fail2ban", Title: "Fail2ban (netfilter)", Group: "Security", Get: "get/fail2ban", Edit: "edit/fail2ban", Object: true},
	{ID: "quarantine", Title: "Quarantine", Group: "Mail flow", Get: "get/quarantine/all", Edit: "edit/qitem", Delete: "delete/qitem", Key: "id"},
	{ID: "queue", Title: "Mail queue", Group: "Mail flow", Get: "get/mailq/all", Edit: "edit/mailq", Delete: "delete/mailq", Key: "queue_id"},
	{ID: "rspamd-setting", Title: "Rspamd settings maps", Group: "Rspamd", Get: "get/rsetting/all", Add: "add/rsetting", Edit: "edit/rsetting", Delete: "delete/rsetting", Key: "id"},
	{ID: "rspamd-actions", Title: "Rspamd actions", Group: "Rspamd", Get: "get/rspamd/actions", Object: true},
	{ID: "rspamd-presets", Title: "Rspamd presets", Group: "Rspamd", Get: "get/presets/rspamd", Object: true},
	{ID: "sieve-presets", Title: "Sieve presets", Group: "Rspamd", Get: "get/presets/sieve", Object: true},
	{ID: "containers", Title: "Containers", Group: "Status", Get: "get/status/containers"},
	{ID: "vmail", Title: "Mail storage", Group: "Status", Get: "get/status/vmail", Object: true},
	{ID: "version", Title: "Version", Group: "Status", Get: "get/status/version", Object: true},
	{ID: "host", Title: "Host", Group: "Status", Get: "get/status/host", Object: true},
	{ID: "last-login", Title: "Last logins", Group: "Status", Get: "get/last-login/{for}", For: "mailbox", Object: true},
}

// Logs are the logs mailcow's API reads (get/logs/<log>/<count>).
var Logs = []string{"postfix", "dovecot", "sogo", "rspamd-history", "rspamd-stats", "netfilter", "autodiscover", "watchdog", "acme", "api", "ratelimited", "ui", "sasl", "cron"}

var forPattern = regexp.MustCompile(`^[A-Za-z0-9._@+-]{1,254}$`)

func kind(id string) (Kind, bool) {
	for _, k := range Kinds {
		if k.ID == id {
			return k, true
		}
	}
	return Kind{}, false
}

// path fills a kind's read path, checking the value it names.
func (k Kind) path(value string) (string, bool) {
	if k.For == "" {
		return k.Get, value == ""
	}
	if !forPattern.MatchString(value) {
		return "", false
	}
	return strings.ReplaceAll(k.Get, "{for}", url.PathEscape(value)), true
}

// Catalog lists the kinds and logs, for the page's sections and the API
// console.
type Catalog struct {
	Kinds []Kind   `json:"kinds"`
	Logs  []string `json:"logs"`
}

func (m *Module) kinds(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	platform.JSON(w, 200, Catalog{Kinds: Kinds, Logs: Logs})
}
