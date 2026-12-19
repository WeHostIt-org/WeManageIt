package pluginkit

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Plugin API 17 adds:
//
//   - contributes.flowTemplates: Flow templates the plugin ships, each a
//     JSON file of its bundle in the Builder's copied-nodes form
//     ({kind: "wemanageit/flow-nodes", name, description, fill, nodes,
//     edges}). Core adds them to the default workspace's template library
//     archived (disabled) when the plugin is installed or updated; an
//     administrator restores one to offer it, and uninstalling archives
//     them again. Nothing runs from a template until someone makes a Flow
//     of it and saves and activates that Flow.
//   - host `backups.read`: ctx.backups.state(servers?) reads backup
//     coverage (which servers, volumes and containers backups protect,
//     their policies, last copy and last passed restore test). Never
//     snapshot contents, paths inside them, repository credentials or keys.
//     Only for an administrator calling, or background work of an
//     instance connection; a workspace's connection may not.
//   - connection.auth type `form-login`: Core sends a login form with the
//     connection's fields (secrets included), keeps the session cookies the
//     service sets and adds them to requests to the entry's host, signing
//     in again when they expire or after a 401. Handlers never see the
//     form's values or the cookies.

// FlowTemplateRef is a Flow template a plugin ships (API 17).
type FlowTemplateRef struct {
	ID   string `json:"id"`
	File string `json:"file"`
}

// maxFlowTemplates bounds the templates one plugin ships, and
// maxFlowTemplateBytes each file.
const (
	maxFlowTemplates     = 16
	MaxFlowTemplateBytes = 256 << 10
)

var flowTemplateID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,47}$`)

// api17Problems checks what API 17 adds.
func (m *Manifest) api17Problems(files map[string]bool, bad func(string, ...any)) {
	if m.HostAllowed("backups.read") && m.API < 17 {
		bad("host backups.read needs api 17")
	}
	if m.Contributes == nil || len(m.Contributes.FlowTemplates) == 0 {
		return
	}
	list := m.Contributes.FlowTemplates
	if m.API < 17 {
		bad("contributes.flowTemplates needs api 17")
	}
	if len(list) > maxFlowTemplates {
		bad("contributes.flowTemplates: up to %d", maxFlowTemplates)
	}
	seen := map[string]bool{}
	for _, t := range list {
		w := fmt.Sprintf("flow template %q", t.ID)
		if !flowTemplateID.MatchString(t.ID) {
			bad("%s: id is lowercase letters, digits and dashes", w)
		}
		if seen[t.ID] {
			bad("%s: listed twice", w)
		}
		seen[t.ID] = true
		if path.Ext(t.File) != ".json" || strings.Contains(t.File, "..") || strings.HasPrefix(t.File, "/") {
			bad("%s: file is a .json file of the bundle", w)
		} else if files != nil && !files[t.File] {
			bad("%s: %s is not in the bundle", w, t.File)
		}
	}
}

// grants17 names what API 17 asks consent for: each Flow template, and
// sending sites' host names to WeManageIt (site-route).
func (m *Manifest) grants17() []string {
	out := []string{}
	if m.API < 17 || m.Contributes == nil {
		return out
	}
	for _, t := range m.Contributes.FlowTemplates {
		out = append(out, "flow-template:"+t.ID)
	}
	if m.Contributes.SiteRoute != nil {
		out = append(out, "site-route")
	}
	return out
}

// FormLogin is a form-login credential (API 17): Core sends the login
// form itself, with the connection's fields filled in, keeps the cookies
// the service sets in answer, and sends them with each request to the
// entry's host. The plugin's handlers never see the form's values or the
// cookies.
type FormLogin struct {
	// URL is where the form is sent: the entry's host followed by a path,
	// such as "{url}/admin" or "https://panel.example.com/login".
	URL string `json:"url"`
	// Method is POST (the default) or PUT; BodyType form (the default) or
	// json.
	Method   string `json:"method,omitempty"`
	BodyType string `json:"bodyType,omitempty"`
	// Body is the form's fields: templates over the connection's fields,
	// secrets included.
	Body map[string]string `json:"body"`
	// Cookies are the names of the cookies that make up the session; Core
	// keeps only those, and signing in failed unless the service set at
	// least one of them.
	Cookies []string `json:"cookies"`
	// Success says when the answer to the form is a successful sign-in;
	// without it only a 2xx answer that sets a session cookie is.
	Success *FormSuccess `json:"success,omitempty"`
}

// FormSuccess is a form login's success check: the answer's status is one
// of Status (such as a 302 to the dashboard), and, when Cookie is set,
// that cookie (one of the form's cookies) is set by the answer with a
// value other than any it had before signing in (Core reads the form's
// address first for that).
type FormSuccess struct {
	Status []int  `json:"status,omitempty"`
	Cookie string `json:"cookie,omitempty"`
}

var cookieName = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+.^_|~-]{1,64}$`)

// formLoginProblems checks a form-login entry.
func (m *Manifest) formLoginProblems(w string, a Auth, conn map[string]Field, field func(name, v string, secret bool), bad func(string, ...any)) {
	if m.API < 17 {
		bad("%s: form-login needs api 17", w)
	}
	f := a.Form
	if f == nil {
		bad("%s: form-login needs form", w)
		return
	}
	host := a.Host
	if !strings.HasPrefix(host, "{") {
		host = "https://" + host
	}
	if !strings.HasPrefix(f.URL, host+"/") || strings.Contains(f.URL, "..") || strings.ContainsAny(f.URL, " ?#") {
		bad("%s: form url is the entry's host followed by a path, such as %s/login", w, host)
	}
	if f.Method != "" && f.Method != "POST" && f.Method != "PUT" {
		bad("%s: form method is POST or PUT", w)
	}
	if f.BodyType != "" && f.BodyType != "form" && f.BodyType != "json" {
		bad("%s: form bodyType is form or json", w)
	}
	if len(f.Body) == 0 || len(f.Body) > 10 {
		bad("%s: form body has 1 to 10 fields", w)
	}
	secret := false
	for k, v := range f.Body {
		if k == "" || len(k) > 64 {
			bad("%s: form body field names are 1 to 64 characters", w)
		}
		if v != "" {
			field("form body "+k, v, false)
		}
		for _, sm := range templateField.FindAllStringSubmatch(v, -1) {
			if g, ok := conn[sm[1]]; ok && (g.Type == "secret" || g.Type == "sharedValue") {
				secret = true
			}
		}
	}
	if !secret {
		bad("%s: the form body names at least one secret field", w)
	}
	if len(f.Cookies) == 0 || len(f.Cookies) > 10 {
		bad("%s: form cookies names 1 to 10 cookies", w)
	}
	for _, c := range f.Cookies {
		if !cookieName.MatchString(c) {
			bad("%s: cookie %q is not a cookie name", w, c)
		}
	}
	if d, err := time.ParseDuration(a.TTL); a.TTL != "" && (err != nil || d < time.Minute || d > 24*time.Hour) {
		bad("%s: ttl is a duration from 1m to 24h", w)
	}
	if s := f.Success; s != nil {
		if len(s.Status) == 0 && s.Cookie == "" {
			bad("%s: form success names a status or a cookie", w)
		}
		if len(s.Status) > 10 {
			bad("%s: form success has up to 10 statuses", w)
		}
		for _, st := range s.Status {
			if st < 200 || st > 399 {
				bad("%s: form success status %d is not a 2xx or 3xx status", w, st)
			}
		}
		if s.Cookie != "" && !slices.Contains(f.Cookies, s.Cookie) {
			bad("%s: form success cookie %q is not one of the form's cookies", w, s.Cookie)
		}
	}
}

// wideTableProblems checks a table's connections (API 17).
func (m *Manifest) wideTableProblems(w string, v View, bad func(string, ...any)) {
	if v.Connections == "" {
		return
	}
	switch {
	case m.API < 17:
		bad("%s: connections needs api 17", w)
	case v.Connections != "all":
		bad("%s: connections is all", w)
	case !m.Connection.Multiple:
		bad("%s: connections all is for plugins with several connections", w)
	case v.Paging != "":
		bad("%s: a table with connections all is not paged", w)
	}
}

// searchProblems17 checks a search type's perConnection (API 17).
func (m *Manifest) searchProblems17(bad func(string, ...any)) {
	if m.Contributes == nil {
		return
	}
	for _, t := range m.Contributes.Search {
		if !t.PerConnection {
			continue
		}
		switch {
		case m.API < 17:
			bad("search type %q: perConnection needs api 17", t.Type)
		case t.Mode != "live":
			bad("search type %q: perConnection is for live types", t.Type)
		case !m.Connection.Multiple:
			bad("search type %q: perConnection is for plugins with several connections", t.Type)
		}
	}
}
