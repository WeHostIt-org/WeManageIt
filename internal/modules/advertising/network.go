package advertising

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/probe"
)

// The networks. Their addresses are fixed here: an administrator gives an
// app's ID and secret, never an address, so a connection cannot be pointed
// anywhere else. Tests replace them (fake_test.go).
const (
	Meta   = "meta"
	Google = "google"
	TikTok = "tiktok"
)

// networkOrder is the order they are shown in, which also fixes their
// colours.
var networkOrder = []string{Meta, Google, TikTok}

// results takes what came of Google's ads; the others take it at api.
type endpoints struct{ signIn, token, api, revoke, results string }

var defaultEndpoints = map[string]endpoints{
	Meta: {signIn: "https://www.facebook.com/v26.0/dialog/oauth", token: "https://graph.facebook.com/v26.0/oauth/access_token",
		api: "https://graph.facebook.com/v26.0"},
	Google: {signIn: "https://accounts.google.com/o/oauth2/v2/auth", token: "https://oauth2.googleapis.com/token",
		api: "https://googleads.googleapis.com/v26", revoke: "https://oauth2.googleapis.com/revoke", results: "https://datamanager.googleapis.com/v1/events:ingest"},
	TikTok: {signIn: "https://business-api.tiktok.com/portal/auth", token: "https://business-api.tiktok.com/open_api/v1.3/oauth2/access_token/",
		api: "https://business-api.tiktok.com/open_api/v1.3"},
}

var networkLabels = map[string]string{Meta: "Meta", Google: "Google Ads", TikTok: "TikTok"}

// app is the developer app an installation signs in with.
type app struct{ id, secret, developer string }

// token is a sign-in's result. expires is nil for one that does not end.
type token struct {
	access, refresh string
	expires         *time.Time
}

// person is who signed in at the network.
type person struct{ id, name string }

// foundAccount is an ad account as its network describes it.
type foundAccount struct{ id, manager, name, currency, zone, status, note string }

// foundCampaign is a campaign as its network describes it. budget is in
// millionths; kind is daily, total or empty when the campaign has none of
// its own.
type foundCampaign struct {
	id, name, state, networkState, objective, budgetKind string
	budget                                               *int64
}

// grade is how a network ranks an ad, and how often each person saw it in
// the last 7 days.
type grade struct {
	quality, engagement, conversion string
	frequency                       *float64
}

// foundDay is what a campaign cost and did on one day of its account.
type foundDay struct {
	campaign, name, day        string
	spend, impressions, clicks int64
	results                    float64
}

// network is one ad network's API.
type network interface {
	// signInURL is where a person allows the app to read their accounts.
	signInURL(a app, redirect, state, challenge string) string
	// exchange turns the code the network returned with into a token, and
	// says who signed in.
	exchange(ctx context.Context, a app, redirect, code, verifier string) (token, person, error)
	// renew gets a new access token; networks without one answer
	// errSignIn.
	renew(ctx context.Context, a app, t token) (token, error)
	accounts(ctx context.Context, a app, t token) ([]foundAccount, error)
	campaigns(ctx context.Context, a app, t token, x foundAccount) ([]foundCampaign, error)
	days(ctx context.Context, a app, t token, x foundAccount, since, until time.Time) ([]foundDay, error)
	// ads are an account's ad sets and ads, adDays what each ad did, and
	// rankings how the network grades them.
	ads(ctx context.Context, s session, x foundAccount) ([]foundSet, []foundAd, error)
	adDays(ctx context.Context, s session, x foundAccount, since, until time.Time) ([]foundAdDay, error)
	rankings(ctx context.Context, s session, x foundAccount) (map[string]grade, error)
	// choices are what a campaign is made from: pages, pixels, audiences,
	// places.
	choices(ctx context.Context, s session, x foundAccount, kind, q, page string) ([]Choice, error)
	// ready adds what the network itself would refuse, and steps are what
	// publishing takes, in order. take does one of them, and look finds
	// what it may have made when the network did not answer.
	ready(p *Preflight, a Account, d *Draft, assets map[string]Asset)
	steps(d *Draft, ads []PlannedAd) []Step
	take(ctx context.Context, w *work) (string, error)
	look(ctx context.Context, w *work) ([]Found, error)
	// current is something as the network has it now; turn starts or pauses
	// it, and setBudget changes the budget it has.
	current(ctx context.Context, s session, x foundAccount, level, id string) (live, error)
	turn(ctx context.Context, s session, x foundAccount, level, id string, on bool) error
	setBudget(ctx context.Context, s session, x foundAccount, level, id string, amount int64) error
	// report sends a result of your own back, for the ad that led to it.
	report(ctx context.Context, s session, x foundAccount, t Target, r Result) error
	// revoke takes the app's access away at the network.
	revoke(ctx context.Context, a app, t token, p person) error
}

func (m *Module) allNetworks() map[string]network {
	c := &caller{m: m}
	return map[string]network{
		Meta:   &meta{c, defaultEndpoints[Meta]},
		Google: &google{c, defaultEndpoints[Google]},
		TikTok: &tiktok{c, defaultEndpoints[TikTok]},
	}
}

// errSignIn means the network no longer accepts the sign-in.
var errSignIn = errors.New("the sign-in is no longer valid")

// networkError is a network's refusal, in words a person can act on.
type networkError struct {
	network, message, code string
	status                 int
	// wait is how long the network asked to be left alone.
	wait time.Duration
	// signIn says that only signing in again helps.
	signIn bool
}

func (e *networkError) Error() string {
	s := networkLabels[e.network] + " answered: " + e.message
	if e.code != "" {
		s += " (" + e.code + ")"
	}
	return s
}

func (e *networkError) Is(target error) bool { return target == errSignIn && e.signIn }

const (
	maxAnswer    = 16 << 20
	maxPages     = 200
	maxAccounts  = 1000
	maxCampaigns = 20000
	maxDays      = 200000
)

var errTooMuch = errors.New("the network's answer is longer than WeManageIt reads")

// caller is the HTTP part the networks share: guarded, bounded, and never
// putting a secret in an error.
type caller struct{ m *Module }

// guardedClient refuses private addresses and redirects: a network needs
// neither, and a redirect would carry the token away.
var guardedClient = &http.Client{
	Timeout: 60 * time.Second,
	Transport: &http.Transport{
		DialContext:           probe.GuardedDialer(false, 10*time.Second).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 45 * time.Second,
		MaxIdleConnsPerHost:   4,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// send makes a request and reads its answer. secrets are kept out of errors.
func (c *caller) send(req *http.Request, label string, secrets ...string) (int, http.Header, []byte, error) {
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "WeManageIt")
	if err := c.allow(req.Context(), label, isWrite(req)); err != nil {
		return 0, nil, nil, err
	}
	client := c.m.Client
	if client == nil {
		if client = guardedClient; req.ContentLength > 1<<20 {
			client = bigClient
		}
	}
	res, err := client.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			// The address may hold a secret; the cause does not.
			err = u.Err
		}
		return 0, nil, nil, fmt.Errorf("could not reach %s: %s", networkLabels[label], scrub(err.Error(), secrets...))
	}
	defer res.Body.Close()
	c.noted(req.Context(), label, res.StatusCode, res.Header)
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	if err != nil {
		return res.StatusCode, res.Header, nil, fmt.Errorf("%s stopped answering", networkLabels[label])
	}
	if len(raw) > maxAnswer {
		return res.StatusCode, res.Header, nil, errTooMuch
	}
	return res.StatusCode, res.Header, raw, nil
}

func scrub(s string, secrets ...string) string {
	for _, v := range secrets {
		if len(v) >= 4 {
			s = strings.ReplaceAll(s, v, "[redacted]")
			s = strings.ReplaceAll(s, url.QueryEscape(v), "[redacted]")
		}
	}
	return clip(s, 300)
}

// clip makes a network's text printable and bounded.
func clip(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || (r >= 0x7f && r < 0xa0) || r == '\u2028' || r == '\u2029' || (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069') {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > n {
		s = string([]rune(s)[:n])
	}
	return s
}

func decode(raw []byte, v any, label string) error {
	if json.Unmarshal(raw, v) != nil {
		return fmt.Errorf("%s answered something WeManageIt does not understand", networkLabels[label])
	}
	return nil
}

var idText = regexp.MustCompile(`^[0-9]{1,40}$`)

// checkID refuses anything but digits, so an ID can stand in an address.
func checkID(label, id string) error {
	if !idText.MatchString(id) {
		return fmt.Errorf("%s sent an account ID that is not a number", networkLabels[label])
	}
	return nil
}

// currencyOf is an ISO code, or nothing.
func currencyOf(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	if len(s) != 3 || strings.Trim(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		return ""
	}
	return s
}

// zoneOf is a time zone Go knows, else UTC.
func zoneOf(s string) string {
	if s == "" || s == "Local" {
		return "UTC"
	}
	if _, err := time.LoadLocation(s); err != nil {
		return "UTC"
	}
	return s
}

// micros reads a decimal amount in millionths, times by. It never goes
// through a float, so a cent is never lost.
func micros(s string, by int64) (int64, error) {
	if s = strings.TrimSpace(s); s == "" {
		return 0, nil
	}
	v, ok := new(big.Rat).SetString(s)
	if !ok || len(s) > 40 || strings.ContainsAny(s, "/eExX") {
		return 0, errors.New("a network sent an amount that is not a number")
	}
	v.Mul(v, new(big.Rat).SetInt64(by))
	n := new(big.Int).Quo(v.Num(), v.Denom())
	if !n.IsInt64() {
		return 0, errors.New("a network sent an amount that is too large")
	}
	return n.Int64(), nil
}

// count reads a whole number the networks send as text.
func count(s string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func number(s string) float64 {
	n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || n < 0 || n > 1e15 {
		return 0
	}
	return n
}

// text is a value a network sends as a string or a number.
type text string

func (t *text) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*t = text(s)
		return nil
	}
	if string(b) == "null" {
		return nil
	}
	*t = text(b)
	return nil
}

func in(seconds int64, now time.Time) *time.Time {
	if seconds <= 0 {
		return nil
	}
	at := now.Add(time.Duration(min(seconds, 10*365*86400)) * time.Second)
	return &at
}

func firstOf(list ...string) string {
	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}
