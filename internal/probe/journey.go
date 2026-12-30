package probe

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"
)

// A journey is an ordered list of steps checked as one monitor: requests
// that hand values on to the next (journey), or actions in a headless
// browser (browser-journey, journeybrowser.go). Each run starts with no
// cookies and no variables but its own secrets, reaches only the hosts the
// monitor lists, and never repeats a value it found in what it reports.
const (
	TypeJourney        = "journey"
	TypeBrowserJourney = "browser-journey"
)

func init() {
	Register(TypeJourney, checkJourney)
	RegisterValidator(TypeJourney, func(s *Spec) error { return validateJourney(s, false) })
}

// Limits of one journey.
const (
	maxJourneySteps    = 30
	maxJourneyHosts    = 50
	maxJourneySecrets  = 20
	maxJourneyRules    = 20
	maxJourneyRedirect = 10
	maxJourneyValue    = 8 << 10
	maxJourneyTemplate = 64 << 10
)

// Journey is what a journey monitor does.
type Journey struct {
	Steps []JourneyStep `json:"steps"`
	// Hosts are the only hosts a run may reach: example.com,
	// *.example.com or host:port. Empty means the hosts the steps'
	// addresses name.
	Hosts []string `json:"hosts,omitempty"`
	// Secrets are values steps use as {{NAME}}; sealed at rest.
	Secrets map[string]string `json:"secrets,omitempty"`
	// Credentials fill more secrets from the Credentials store.
	Credentials []JourneyCredential `json:"credentials,omitempty"`
	// Screenshot keeps a picture of the page when a browser step fails,
	// for ScreenshotDays days. Pictures can show what the page shows.
	Screenshot     bool `json:"screenshot,omitempty"`
	ScreenshotDays int  `json:"screenshotDays,omitempty"`
	// ScreenshotAlways also takes the picture when every step passes: a
	// check asked for as evidence, never a stored setting.
	ScreenshotAlways bool `json:"-"`
}

// JourneyCredential fills the secret Name with a field of a Credential.
type JourneyCredential struct {
	Name       string `json:"name"`
	Workspace  string `json:"workspaceId"`
	Credential string `json:"credentialId"`
	Field      string `json:"field"`
	// User is who chose it: their access is checked for every run.
	User string `json:"userId,omitempty"`
}

// JourneyStep is one step: a request, or in a browser journey an action.
type JourneyStep struct {
	Name string `json:"name"`
	// TimeoutMs bounds the step; 0 is what is left of the journey's time.
	TimeoutMs int `json:"timeoutMs,omitempty"`
	// Retries repeats a failed step, 0 to 3 times. Only for steps that can
	// safely be sent twice.
	Retries int `json:"retries,omitempty"`

	Method              string            `json:"method,omitempty"`
	URL                 string            `json:"url,omitempty"`
	Headers             map[string]string `json:"headers,omitempty"`
	Body                string            `json:"body,omitempty"`
	BodyEncoding        string            `json:"bodyEncoding,omitempty"`
	AcceptedStatusCodes []string          `json:"acceptedStatusCodes,omitempty"`
	// NoRedirects takes a redirect as the answer instead of following it.
	NoRedirects bool `json:"noRedirects,omitempty"`

	Save    []JourneySave   `json:"save,omitempty"`
	Expects []JourneyExpect `json:"expects,omitempty"`

	// Browser steps (see journeybrowser.go).
	Action   string `json:"action,omitempty"`
	Selector string `json:"selector,omitempty"`
	Value    string `json:"value,omitempty"`
}

// JourneySave keeps a part of the answer as {{Name}} for later steps.
type JourneySave struct {
	Name string `json:"name"`
	// From is cookie, header, json, regex, css or, in a browser, text.
	From string `json:"from"`
	// Expr is the cookie's or header's name, a path (data.items[0].id), a
	// pattern (its first group counts) or a CSS selector.
	Expr string `json:"expr"`
	// Attribute is the element's attribute to take instead of its text.
	Attribute string `json:"attribute,omitempty"`
}

// JourneyExpect compares a part of the answer.
type JourneyExpect struct {
	// From is as in JourneySave, or status, body, duration (ms), url,
	// title.
	From      string `json:"from"`
	Expr      string `json:"expr,omitempty"`
	Attribute string `json:"attribute,omitempty"`
	// Operator is one of Operators, exists, missing or matches.
	Operator string `json:"operator"`
	Value    string `json:"value,omitempty"`
}

// StepResult is what one step did.
type StepResult struct {
	Name string `json:"name"`
	// State is passed, failed or skipped (after a failed step).
	State string `json:"state"`
	// StartMs is when it started, from the journey's start.
	StartMs    int `json:"startMs"`
	DurationMs int `json:"durationMs"`
	// Status is the last answer's HTTP status.
	Status  int    `json:"status,omitempty"`
	Message string `json:"message,omitempty"`
	Tries   int    `json:"tries,omitempty"`
	// Where a request's time went.
	DNSMs     int   `json:"dnsMs,omitempty"`
	ConnectMs int   `json:"connectMs,omitempty"`
	TLSMs     int   `json:"tlsMs,omitempty"`
	WaitMs    int   `json:"waitMs,omitempty"`
	ReceiveMs int   `json:"receiveMs,omitempty"`
	Bytes     int64 `json:"bytes,omitempty"`
}

// JourneyResult is a run in detail.
type JourneyResult struct {
	Steps []StepResult `json:"steps"`
	// Requests, Console and Blocked come from a browser: its slowest and
	// failed requests, errors the page wrote, and hosts it was refused.
	Requests []PageRequest `json:"requests,omitempty"`
	Console  []string      `json:"console,omitempty"`
	Blocked  []string      `json:"blocked,omitempty"`
}

// PageRequest is one request of a page, without its query.
type PageRequest struct {
	Method     string `json:"method"`
	URL        string `json:"url"`
	Type       string `json:"type"`
	Status     int    `json:"status,omitempty"`
	StartMs    int    `json:"startMs"`
	DurationMs int    `json:"durationMs"`
	Bytes      int64  `json:"bytes,omitempty"`
	Error      string `json:"error,omitempty"`
}

var (
	journeyName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,39}$`)
	journeyVar  = regexp.MustCompile(`\{\{\s*([A-Za-z][A-Za-z0-9_]{0,39})\s*\}\}`)
	journeyHost = regexp.MustCompile(`^(\*\.)?[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?(:[0-9]{1,5})?$`)
	journeyPath = regexp.MustCompile(`^[^.\[\]]+(\[\d{1,6}\])*(\.[^.\[\]]+(\[\d{1,6}\])*)*$|^(\[\d{1,6}\])+(\.[^.\[\]]+(\[\d{1,6}\])*)*$`)
)

// journeySecretHeaders carry credentials: their value has to come from a
// secret, since steps are shown to everyone who may read the monitor.
var journeySecretHeaders = []string{"authorization", "proxy-authorization", "cookie", "x-api-key", "x-auth-token", "api-key", "x-csrf-token"}

// secretish are words in a form field or JSON name whose value should be a
// secret.
var secretish = regexp.MustCompile(`(?i)(password|passwd|secret|token|api_?key)["']?\s*[:=]\s*["']?([^"'&\s,}]+)`)

func validateJourney(s *Spec, browser bool) error {
	j := s.Journey
	if j == nil || len(j.Steps) == 0 {
		return errors.New("Add a first step")
	}
	if len(j.Steps) > maxJourneySteps {
		return fmt.Errorf("A journey has up to %d steps", maxJourneySteps)
	}
	if len(j.Secrets)+len(j.Credentials) > maxJourneySecrets {
		return fmt.Errorf("A journey has up to %d secrets", maxJourneySecrets)
	}
	known := map[string]bool{}
	for name, v := range j.Secrets {
		if !journeyName.MatchString(name) {
			return fmt.Errorf("%q is not a name for a secret: use letters, digits and _", clipText(name, 40))
		}
		if len(v) > maxJourneyValue {
			return fmt.Errorf("The secret %s is too long", name)
		}
		known[name] = true
	}
	for _, c := range j.Credentials {
		if !journeyName.MatchString(c.Name) || known[c.Name] {
			return fmt.Errorf("%q cannot name a secret, or names two", clipText(c.Name, 40))
		}
		if c.Credential == "" || c.Field == "" {
			return fmt.Errorf("Choose the Credential and the field for %s", c.Name)
		}
		known[c.Name] = true
	}
	if len(j.Hosts) > maxJourneyHosts {
		return fmt.Errorf("List up to %d hosts", maxJourneyHosts)
	}
	for i, h := range j.Hosts {
		h = strings.ToLower(strings.TrimSpace(h))
		if !journeyHost.MatchString(h) && net.ParseIP(strings.Trim(h, "[]")) == nil {
			return fmt.Errorf("%q is not a host: write example.com, *.example.com or example.com:8443", clipText(h, 80))
		}
		j.Hosts[i] = h
	}
	if j.ScreenshotDays < 0 || j.ScreenshotDays > 30 {
		return errors.New("Keep screenshots for 1 to 30 days")
	}
	hosts := j.allowed()
	for i := range j.Steps {
		st := &j.Steps[i]
		st.Name = strings.TrimSpace(st.Name)
		label := fmt.Sprintf("Step %d", i+1)
		if st.Name == "" || utf8.RuneCountInString(st.Name) > 80 {
			return fmt.Errorf("%s: name it in up to 80 characters", label)
		}
		if err := st.validate(browser, known, hosts); err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
	}
	if a := s.Auth; a != nil && a.Method != "" && a.Method != "mtls" {
		return errors.New("Send credentials in a step's headers, from a secret")
	}
	if !browser {
		return validateHTTPExtras(s)
	}
	return nil
}

func (st *JourneyStep) validate(browser bool, known map[string]bool, hosts []string) error {
	if st.TimeoutMs < 0 || st.TimeoutMs > 120000 {
		return errors.New("A step takes up to 120 seconds")
	}
	if st.Retries < 0 || st.Retries > 3 {
		return errors.New("Try a step again 0 to 3 times")
	}
	if len(st.Save) > maxJourneyRules || len(st.Expects) > maxJourneyRules {
		return fmt.Errorf("A step saves and expects up to %d values each", maxJourneyRules)
	}
	uses := []string{st.URL, st.Body, st.Value, st.Selector}
	for k, v := range st.Headers {
		if !validHeader(k, v) {
			return fmt.Errorf("%q is not a header", clipText(k, 40))
		}
		if slices.Contains(journeySecretHeaders, strings.ToLower(k)) && !journeyVar.MatchString(v) {
			return fmt.Errorf("The %s header holds a credential: put it in a secret and write {{NAME}} here", k)
		}
		uses = append(uses, v)
	}
	for _, x := range st.Expects {
		uses = append(uses, x.Value)
	}
	for _, text := range uses {
		if len(text) > maxJourneyTemplate {
			return errors.New("The text is too long")
		}
		for _, m := range journeyVar.FindAllStringSubmatch(text, -1) {
			if !known[m[1]] {
				return fmt.Errorf("{{%s}} is not a secret, and no earlier step saves it", m[1])
			}
		}
	}
	for _, m := range secretish.FindAllStringSubmatch(st.Body+"\n"+st.URL, -1) {
		if !strings.Contains(m[2], "{{") {
			return fmt.Errorf("The step holds a %s as text: put it in a secret and write {{NAME}} there", strings.ToLower(m[1]))
		}
	}
	if browser {
		if err := st.validateBrowser(hosts); err != nil {
			return err
		}
	} else {
		if st.Action != "" || st.Selector != "" || st.Value != "" {
			return errors.New("Actions in a page need a browser journey")
		}
		if err := oneOf("method", strings.ToUpper(st.Method), HTTPMethods...); err != nil {
			return err
		}
		if err := oneOf("body encoding", st.BodyEncoding, "json", "form", "xml", "raw"); err != nil {
			return err
		}
		if err := ValidAccepted(st.AcceptedStatusCodes); err != nil {
			return err
		}
		if err := st.validURL(hosts); err != nil {
			return err
		}
	}
	for _, x := range st.Expects {
		if err := x.validate(browser); err != nil {
			return err
		}
	}
	for _, v := range st.Save {
		if !journeyName.MatchString(v.Name) {
			return fmt.Errorf("%q is not a name for a value: use letters, digits and _", clipText(v.Name, 40))
		}
		from := []string{"cookie", "header", "json", "regex", "css"}
		if browser {
			from = []string{"cookie", "css", "regex", "url"}
		}
		if !slices.Contains(from, v.From) {
			return fmt.Errorf("A value is saved from %s", strings.Join(from, ", "))
		}
		if err := validExpr(v.From, v.Expr); err != nil {
			return err
		}
		known[v.Name] = true
	}
	return nil
}

// validURL checks a step's address: its scheme and, when it is written
// out, that its host is allowed. A host from a variable is checked when
// the step runs.
func (st *JourneyStep) validURL(hosts []string) error {
	if strings.TrimSpace(st.URL) == "" {
		return errors.New("Enter the address")
	}
	if host, ok := literalHost(st.URL); ok {
		if err := httpNeedURL(journeyVar.ReplaceAllString(st.URL, "x"), "http", "https"); err != nil {
			return err
		}
		if !hostAllowed(hosts, host) {
			return fmt.Errorf("%s is not among the hosts this journey may reach", host)
		}
		return nil
	}
	if len(hosts) == 0 {
		return errors.New("The host comes from a value: list the hosts this journey may reach")
	}
	return nil
}

func (x JourneyExpect) validate(browser bool) error {
	from := []string{"status", "header", "cookie", "body", "json", "regex", "css", "duration"}
	if browser {
		from = []string{"status", "url", "title", "css", "cookie", "regex", "duration"}
	}
	if !slices.Contains(from, x.From) {
		return fmt.Errorf("Check one of %s", strings.Join(from, ", "))
	}
	if !slices.Contains(Operators, x.Operator) && !slices.Contains([]string{"exists", "missing", "matches"}, x.Operator) {
		return fmt.Errorf("Compare with one of %s, exists, missing, matches", strings.Join(Operators, ", "))
	}
	if x.Operator == "matches" {
		if _, err := regexp.Compile(x.Value); err != nil {
			return errors.New("The pattern to match is not a valid regular expression")
		}
	}
	return validExpr(x.From, x.Expr)
}

func validExpr(from, expr string) error {
	if len(expr) > 1000 {
		return errors.New("The expression is too long")
	}
	switch from {
	case "cookie", "header":
		if strings.TrimSpace(expr) == "" {
			return fmt.Errorf("Name the %s", from)
		}
	case "json":
		if !journeyPath.MatchString(expr) {
			return errors.New("Write a JSON path like data.items[0].id")
		}
	case "regex":
		if _, err := regexp.Compile(expr); err != nil || expr == "" {
			return errors.New("The pattern is not a valid regular expression")
		}
	case "css":
		if _, err := cascadia.ParseGroup(expr); err != nil {
			return errors.New("The CSS selector is not valid")
		}
	}
	return nil
}

func validHeader(k, v string) bool {
	if k == "" || len(k) > 100 || strings.ContainsAny(v, "\r\n\x00") || strings.EqualFold(k, "host") {
		return false
	}
	for _, c := range k {
		if c <= ' ' || c >= 0x7f || strings.ContainsRune(`()<>@,;:\"/[]?={}`, c) {
			return false
		}
	}
	return true
}

// literalHost is the host[:port] written in a step's address, or false when
// a variable is part of it.
func literalHost(raw string) (string, bool) {
	scheme, rest, ok := strings.Cut(strings.TrimSpace(raw), "://")
	if !ok || strings.Contains(scheme, "{") {
		return "", false
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	if strings.Contains(rest, "{{") {
		return "", false
	}
	u, err := url.Parse(scheme + "://" + rest)
	if err != nil {
		return "", false
	}
	return strings.ToLower(u.Host), true
}

// allowed are the hosts a run may reach.
func (j *Journey) allowed() []string {
	if len(j.Hosts) > 0 {
		return j.Hosts
	}
	out := []string{}
	for _, st := range j.Steps {
		if h, ok := literalHost(st.URL); ok && h != "" && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

// AllowedHosts are the hosts a journey sends its secrets to.
func (j *Journey) AllowedHosts() []string { return slices.Clone(j.allowed()) }

// Reaches says whether an entry of another list of hosts lies within this
// journey's.
func (j *Journey) Reaches(entry string) bool {
	list := j.allowed()
	return slices.Contains(list, entry) || !strings.HasPrefix(entry, "*") && hostAllowed(list, entry)
}

// hostAllowed says whether host[:port] is on the list. An entry without a
// port allows every port of its host; *.example.com allows names under it.
func hostAllowed(list []string, host string) bool {
	host = strings.ToLower(host)
	bare := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		bare = h
	}
	bare = strings.Trim(bare, "[]")
	for _, e := range list {
		want := bare
		if _, port, err := net.SplitHostPort(e); err == nil && port != "" {
			want = host
		} else {
			e = strings.Trim(e, "[]")
		}
		if suffix, wild := strings.CutPrefix(e, "*"); wild {
			if strings.HasSuffix(want, suffix) && len(want) > len(suffix) {
				return true
			}
		} else if e == want {
			return true
		}
	}
	return false
}

// addressAllowed is hostAllowed for an address, with its scheme's port.
func addressAllowed(list []string, u *url.URL) bool {
	return u.User == nil && (hostAllowed(list, u.Host) || hostAllowed(list, hostPortOf(u)))
}

func clipText(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

// journeyRun is one run's variables and what must not be repeated.
type journeyRun struct {
	vars  map[string]string
	hosts []string
	start time.Time
	// cert is the first certificate a request met.
	cert *Cert
}

func newJourneyRun(s *Spec) *journeyRun {
	r := &journeyRun{vars: map[string]string{}, hosts: s.Journey.allowed(), start: time.Now()}
	for k, v := range s.Journey.Secrets {
		r.vars[k] = v
	}
	return r
}

// fill replaces {{NAME}}; esc encodes the value for where it goes.
func (r *journeyRun) fill(text string, esc func(string) string) (string, error) {
	var missing string
	out := journeyVar.ReplaceAllStringFunc(text, func(m string) string {
		name := journeyVar.FindStringSubmatch(m)[1]
		v, ok := r.vars[name]
		if !ok {
			missing = name
			return ""
		}
		if esc != nil {
			v = esc(v)
		}
		return v
	})
	if missing != "" {
		return "", fmt.Errorf("{{%s}} has no value", missing)
	}
	return out, nil
}

// mask hides every secret and saved value in text that leaves the run,
// also as it looks inside an address.
func (r *journeyRun) mask(text string) string {
	list := []string{}
	for _, v := range r.vars {
		list = append(list, v, url.QueryEscape(v), url.PathEscape(v), escapeURL(v))
	}
	slices.SortFunc(list, func(a, b string) int { return len(b) - len(a) })
	return redactSecrets(text, list...)
}

// stepError is what did not show in time. It says more than that the time
// ran out.
type stepError struct{ error }

// escapeURL makes a value safe in a path and in a query alike.
func escapeURL(v string) string { return strings.ReplaceAll(url.QueryEscape(v), "+", "%20") }

func (r *journeyRun) address(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	// A value an address starts with (a link a page gave) is taken as it
	// is; inside one, it cannot change what the address means.
	first, rest := "", raw
	if at := journeyVar.FindStringIndex(raw); at != nil && at[0] == 0 {
		first, rest = raw[:at[1]], raw[at[1]:]
	}
	first, err := r.fill(first, nil)
	if err != nil {
		return nil, err
	}
	host := ""
	if scheme, after, ok := strings.Cut(rest, "://"); ok && first == "" {
		end := strings.IndexAny(after, "/?#")
		if end < 0 {
			end = len(after)
		}
		if host, err = r.fill(after[:end], nil); err != nil {
			return nil, err
		}
		if strings.ContainsAny(host, "/?#@\\") {
			return nil, errors.New("the host in the address is not a host")
		}
		first, rest = scheme+"://"+host, after[end:]
	}
	if rest, err = r.fill(rest, escapeURL); err != nil {
		return nil, err
	}
	u, err := url.Parse(first + rest)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("the address is not an http:// or https:// address")
	}
	if !addressAllowed(r.hosts, u) {
		return nil, fmt.Errorf("%s is not among the hosts this journey may reach", r.mask(u.Hostname()))
	}
	return u, nil
}

// checkJourney runs the requests in order and stops at the first step that
// fails.
func checkJourney(ctx context.Context, s *Spec, env *Env) Result {
	if s.Journey == nil {
		return fail("the journey has no steps")
	}
	run := newJourneyRun(s)
	jar, _ := cookiejar.New(nil)
	return run.steps(ctx, s, func(ctx context.Context, st *JourneyStep, out *StepResult) error {
		return run.request(ctx, s, env, jar, st, out)
	}, nil)
}

// steps runs a journey's steps with do, retrying each as asked, and sums
// them up. detail, when set, may add to the result before it is judged.
func (r *journeyRun) steps(ctx context.Context, s *Spec, do func(context.Context, *JourneyStep, *StepResult) error, detail func(*JourneyResult)) Result {
	out := JourneyResult{Steps: make([]StepResult, len(s.Journey.Steps))}
	res := Result{Up: true, Message: fmt.Sprintf("%d of %d steps passed", len(s.Journey.Steps), len(s.Journey.Steps))}
	for i := range s.Journey.Steps {
		st := &s.Journey.Steps[i]
		sr := &out.Steps[i]
		sr.Name, sr.State = st.Name, "skipped"
		if !res.Up {
			continue
		}
		start := time.Now()
		sr.StartMs = ms(start.Sub(r.start))
		var err error
		for sr.Tries = 1; ; sr.Tries++ {
			err = r.once(ctx, st, sr, do)
			if err == nil || sr.Tries > st.Retries || ctx.Err() != nil {
				break
			}
			select {
			case <-time.After(time.Duration(sr.Tries) * 500 * time.Millisecond):
			case <-ctx.Done():
			}
		}
		sr.DurationMs = ms(time.Since(start))
		sr.State = "passed"
		if err != nil {
			sr.State, sr.Message = "failed", clipText(r.mask(err.Error()), 300)
			res = fail("step %d (%s): %s", i+1, st.Name, sr.Message)
		}
	}
	if detail != nil {
		detail(&out)
	}
	res.Journey, res.Cert = &out, r.cert
	res.Latency = time.Since(r.start)
	return res
}

func (r *journeyRun) once(ctx context.Context, st *JourneyStep, sr *StepResult, do func(context.Context, *JourneyStep, *StepResult) error) error {
	if st.TimeoutMs > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(st.TimeoutMs)*time.Millisecond)
		defer cancel()
	}
	tries := sr.Tries
	*sr = StepResult{Name: sr.Name, State: sr.State, StartMs: sr.StartMs, Tries: tries}
	err := do(ctx, st, sr)
	if late := (stepError{}); err != nil && ctx.Err() != nil && !errors.As(err, &late) {
		return errors.New("took too long")
	}
	return err
}

func ms(d time.Duration) int { return int(d / time.Millisecond) }

// request sends one step's request. Every address, redirects included, has
// to be on the journey's list, and every connection passes the guard.
func (r *journeyRun) request(ctx context.Context, s *Spec, env *Env, jar http.CookieJar, st *JourneyStep, out *StepResult) error {
	u, err := r.address(st.URL)
	if err != nil {
		return err
	}
	esc := func(string) string { return "" }
	switch st.BodyEncoding {
	case "", "json":
		esc = func(v string) string { b, _ := json.Marshal(v); return string(b[1 : len(b)-1]) }
	case "form":
		esc = url.QueryEscape
		if strings.HasPrefix(strings.TrimSpace(st.Body), "{") {
			esc = func(v string) string { b, _ := json.Marshal(v); return string(b[1 : len(b)-1]) }
		}
	case "xml":
		esc = html.EscapeString
	case "raw":
		esc = nil
	}
	one := *s
	one.Type, one.Journey = "http", nil
	one.Method, one.BodyEncoding = st.Method, st.BodyEncoding
	if one.Body, err = r.fill(st.Body, esc); err != nil {
		return err
	}
	one.Headers = map[string]string{}
	for k, v := range st.Headers {
		if v, err = r.fill(v, nil); err != nil {
			return err
		}
		if strings.ContainsAny(v, "\r\n\x00") {
			return fmt.Errorf("the value for the %s header has a line break", k)
		}
		one.Headers[k] = v
	}
	client, cfg, err := httpClient(&one, env, true)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	client.Jar = jar
	follow := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if st.NoRedirects {
			return http.ErrUseLastResponse
		}
		if len(via) > maxJourneyRedirect {
			return errors.New("too many redirects")
		}
		if !addressAllowed(r.hosts, req.URL) {
			return fmt.Errorf("a redirect leads to %s, which is not among the hosts this journey may reach", clipText(req.URL.Hostname(), 100))
		}
		if !strings.EqualFold(hostPortOf(req.URL), hostPortOf(via[0].URL)) || req.URL.Scheme != via[0].URL.Scheme {
			// Headers may hold the first host's credentials.
			for k := range one.Headers {
				req.Header.Del(k)
			}
		}
		return follow(req, via)
	}
	var tm stepTimes
	req, err := httpRequest(httptrace.WithClientTrace(ctx, tm.trace()), &one, u)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "WeManageIt-Journey/1")
	for k, v := range one.Headers {
		if strings.EqualFold(k, "user-agent") {
			req.Header.Set(k, v)
		}
	}
	began := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return errors.New(httpErrMessage(err))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, httpBodyLimit))
	tm.fill(out)
	took := time.Since(began)
	out.Status, out.Bytes, out.ReceiveMs = resp.StatusCode, int64(len(body)), ms(time.Since(tm.at(&tm.first)))
	if r.cert == nil {
		r.cert = certOf(resp.TLS, cfg, resp.Request.URL.Hostname())
	}
	if err != nil {
		return errors.New("reading the answer: " + httpErrMessage(err))
	}
	if !AcceptedStatus(resp.StatusCode, st.AcceptedStatusCodes) && !(st.NoRedirects && len(st.AcceptedStatusCodes) == 0 && httpIsRedirect(resp.StatusCode)) {
		return fmt.Errorf("answered %s", httpStatusText(resp))
	}
	a := &answerOf{resp: resp, body: body, took: took, jar: jar}
	return r.judge(ctx, st, a.get)
}

// getter finds a part of a step's answer; ok is false when it is not there.
type getter func(ctx context.Context, from, expr, attribute string) (value string, ok bool, err error)

// judge checks what a step expects, then keeps what it saves. A message
// names what was looked for and never what was found, except for a status
// or a time.
func (r *journeyRun) judge(ctx context.Context, st *JourneyStep, get getter) error {
	for _, x := range st.Expects {
		found, ok, err := get(ctx, x.From, x.Expr, x.Attribute)
		if err != nil {
			return err
		}
		what := describe(x.From, x.Expr)
		want, err := r.fill(x.Value, nil)
		if err != nil {
			return err
		}
		switch x.Operator {
		case "exists":
			if !ok {
				return fmt.Errorf("%s is missing", what)
			}
			continue
		case "missing":
			if ok {
				return fmt.Errorf("%s is there", what)
			}
			continue
		}
		if !ok {
			return fmt.Errorf("%s is missing", what)
		}
		var held bool
		if x.Operator == "matches" {
			re, err := regexp.Compile(x.Value)
			if err != nil {
				return errors.New("the pattern to match is not valid")
			}
			held = re.MatchString(found)
		} else if held, err = compare(found, x.Operator, want); err != nil {
			return fmt.Errorf("%s is not a number", what)
		}
		if !held {
			if x.From == "status" || x.From == "duration" {
				return fmt.Errorf("%s is %s, expected %s %s", what, found, x.Operator, want)
			}
			return fmt.Errorf("%s is not what the step expects", what)
		}
	}
	for _, v := range st.Save {
		found, ok, err := get(ctx, v.From, v.Expr, v.Attribute)
		if err != nil {
			return err
		}
		if !ok || found == "" {
			return fmt.Errorf("%s, to save as %s, is missing", describe(v.From, v.Expr), v.Name)
		}
		if len(found) > maxJourneyValue {
			return fmt.Errorf("%s, to save as %s, is too long", describe(v.From, v.Expr), v.Name)
		}
		r.vars[v.Name] = found
	}
	return nil
}

func describe(from, expr string) string {
	expr = clipText(expr, 80)
	switch from {
	case "status":
		return "the status"
	case "duration":
		return "the time in ms"
	case "body":
		return "the answer"
	case "title":
		return "the page's title"
	case "url":
		return "the page's address"
	case "regex":
		return "a match for " + expr
	case "css":
		return "the element " + expr
	case "json":
		return "the value " + expr
	}
	return "the " + from + " " + expr
}

// answerOf is a request's answer.
type answerOf struct {
	resp *http.Response
	body []byte
	took time.Duration
	jar  http.CookieJar
	doc  *html.Node
}

func (a *answerOf) get(_ context.Context, from, expr, attribute string) (string, bool, error) {
	switch from {
	case "status":
		return strconv.Itoa(a.resp.StatusCode), true, nil
	case "duration":
		return strconv.Itoa(ms(a.took)), true, nil
	case "body":
		return string(a.body), true, nil
	case "header":
		v := a.resp.Header.Values(expr)
		return strings.Join(v, ", "), len(v) > 0, nil
	case "cookie":
		for _, c := range a.resp.Cookies() {
			if c.Name == expr {
				return c.Value, true, nil
			}
		}
		for _, c := range a.jar.Cookies(a.resp.Request.URL) {
			if c.Name == expr {
				return c.Value, true, nil
			}
		}
		return "", false, nil
	case "json":
		return jsonAt(a.body, expr)
	case "regex":
		return regexIn(string(a.body), expr)
	case "css":
		if a.doc == nil {
			doc, err := html.Parse(strings.NewReader(string(a.body)))
			if err != nil {
				return "", false, errors.New("the answer is not a page")
			}
			a.doc = doc
		}
		sel, err := cascadia.ParseGroup(expr)
		if err != nil {
			return "", false, errors.New("the CSS selector is not valid")
		}
		n := cascadia.Query(a.doc, sel)
		if n == nil {
			return "", false, nil
		}
		if attribute != "" {
			for _, at := range n.Attr {
				if strings.EqualFold(at.Key, attribute) {
					return at.Val, true, nil
				}
			}
			return "", false, nil
		}
		return textOf(n), true, nil
	}
	return "", false, fmt.Errorf("cannot look for a %s in an answer", from)
}

func regexIn(text, expr string) (string, bool, error) {
	re, err := regexp.Compile(expr)
	if err != nil {
		return "", false, errors.New("the pattern is not valid")
	}
	m := re.FindStringSubmatch(text)
	if m == nil {
		return "", false, nil
	}
	if len(m) > 1 {
		return m[1], true, nil
	}
	return m[0], true, nil
}

func textOf(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node, int)
	walk = func(n *html.Node, depth int) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		if depth > 200 {
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, depth+1)
		}
	}
	walk(n, 0)
	return strings.Join(strings.Fields(b.String()), " ")
}

// jsonAt follows a path like data.items[0].id. Objects and lists come back
// as JSON.
func jsonAt(body []byte, path string) (string, bool, error) {
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", false, errors.New("the answer is not JSON")
	}
	for _, part := range strings.Split(path, ".") {
		key, rest, _ := strings.Cut(part, "[")
		if key != "" {
			m, ok := v.(map[string]any)
			if !ok {
				return "", false, nil
			}
			if v, ok = m[key]; !ok {
				return "", false, nil
			}
		}
		for rest != "" {
			num, after, _ := strings.Cut(rest, "]")
			i, err := strconv.Atoi(num)
			list, ok := v.([]any)
			if err != nil || !ok || i >= len(list) {
				return "", false, nil
			}
			v, rest = list[i], strings.TrimPrefix(after, "[")
		}
	}
	switch t := v.(type) {
	case nil:
		return "", false, nil
	case string:
		return t, true, nil
	case json.Number:
		return t.String(), true, nil
	case bool:
		return strconv.FormatBool(t), true, nil
	}
	b, _ := json.Marshal(v)
	return string(b), true, nil
}

// stepTimes collects where a request's time went; a redirect adds to it.
type stepTimes struct {
	mu                                   sync.Mutex
	dnsAt, connAt, tlsAt, wroteAt, first time.Time
	dns, conn, tls, wait                 time.Duration
}

func (t *stepTimes) at(p *time.Time) time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	if p.IsZero() {
		return time.Now()
	}
	return *p
}

func (t *stepTimes) trace() *httptrace.ClientTrace {
	mark := func(p *time.Time) { t.mu.Lock(); *p = time.Now(); t.mu.Unlock() }
	add := func(from *time.Time, to *time.Duration) {
		t.mu.Lock()
		if !from.IsZero() {
			*to += time.Since(*from)
			*from = time.Time{}
		}
		t.mu.Unlock()
	}
	return &httptrace.ClientTrace{
		DNSStart:             func(httptrace.DNSStartInfo) { mark(&t.dnsAt) },
		DNSDone:              func(httptrace.DNSDoneInfo) { add(&t.dnsAt, &t.dns) },
		ConnectStart:         func(string, string) { mark(&t.connAt) },
		ConnectDone:          func(string, string, error) { add(&t.connAt, &t.conn) },
		TLSHandshakeStart:    func() { mark(&t.tlsAt) },
		TLSHandshakeDone:     func(tls.ConnectionState, error) { add(&t.tlsAt, &t.tls) },
		WroteRequest:         func(httptrace.WroteRequestInfo) { mark(&t.wroteAt) },
		GotFirstResponseByte: func() { add(&t.wroteAt, &t.wait); mark(&t.first) },
	}
}

func (t *stepTimes) fill(out *StepResult) {
	t.mu.Lock()
	defer t.mu.Unlock()
	out.DNSMs, out.ConnectMs, out.TLSMs, out.WaitMs = ms(t.dns), ms(t.conn), ms(t.tls), ms(t.wait)
}
