package advertising

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeNetworks stands in for Meta, Google and TikTok. Nothing in these
// tests reaches a real network.
type fakeNetworks struct {
	t   *testing.T
	srv *httptest.Server
	mu  sync.Mutex
	// calls are the requests, as "METHOD /path".
	calls []string
	// queries are the full requests, to look for secrets in addresses.
	queries []string
	// answer, when set, answers a request instead of the fake.
	answer func(w http.ResponseWriter, r *http.Request) bool
	// now is the module's clock.
	now func() time.Time
	// spend is what each campaign costs a day, in whole units.
	spend int
	// gone are campaigns no longer listed.
	gone   map[string]bool
	things []*item
	last   int
	// refreshes counts Google's renewed tokens.
	refreshes int
}

func (f *fakeNetworks) count(part string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.Contains(c, part) {
			n++
		}
	}
	return n
}

func (f *fakeNetworks) set(answer func(w http.ResponseWriter, r *http.Request) bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answer = answer
}

func newFakeNetworks(t *testing.T, now func() time.Time) *fakeNetworks {
	f := &fakeNetworks{t: t, now: now, spend: 10, gone: map[string]bool{}, things: started()}
	f.srv = httptest.NewServer(f)
	t.Cleanup(f.srv.Close)
	return f
}

// use points a module at the fake.
func (f *fakeNetworks) use(m *Module) {
	m.Client = f.srv.Client()
	c, u := &caller{m}, f.srv.URL
	m.networks = map[string]network{
		Meta:   &meta{c, endpoints{signIn: u + "/meta/dialog", token: u + "/meta/token", api: u + "/meta"}},
		Google: &google{c, endpoints{signIn: u + "/google/auth", token: u + "/google/token", api: u + "/google", revoke: u + "/google/revoke", results: u + "/google/events:ingest"}},
		TikTok: &tiktok{c, endpoints{signIn: u + "/tiktok/auth", token: u + "/tiktok/token", api: u + "/tiktok"}},
	}
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type obj = map[string]any

func (f *fakeNetworks) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	f.queries = append(f.queries, r.URL.String())
	answer, spend := f.answer, f.spend
	f.mu.Unlock()
	if answer != nil && answer(w, r) || f.more(w, r) {
		return
	}
	switch {
	case strings.HasPrefix(r.URL.Path, "/meta"):
		f.meta(w, r, spend)
	case strings.HasPrefix(r.URL.Path, "/google"):
		f.google(w, r, spend)
	case strings.HasPrefix(r.URL.Path, "/tiktok"):
		f.tiktok(w, r, spend)
	default:
		http.NotFound(w, r)
	}
}

func metaRefusal(w http.ResponseWriter, code int, message string) {
	reply(w, 400, obj{"error": obj{"message": message, "code": code}})
}

func (f *fakeNetworks) meta(w http.ResponseWriter, r *http.Request, spend int) {
	q := r.URL.Query()
	if r.URL.Path == "/meta/token" {
		switch {
		case q.Get("client_secret") != "meta-secret":
			metaRefusal(w, 1, "Error validating client secret.")
		case q.Get("code") == "meta-code" && q.Get("redirect_uri") == "https://wmi.example.com/oauth/advertising":
			reply(w, 200, obj{"access_token": "meta-short", "expires_in": 3600})
		case q.Get("fb_exchange_token") == "meta-short":
			reply(w, 200, obj{"access_token": "meta-long", "expires_in": 60 * 86400})
		default:
			metaRefusal(w, 100, "This authorization code has been used.")
		}
		return
	}
	if r.Header.Get("Authorization") != "Bearer meta-long" || len(q.Get("appsecret_proof")) != 64 {
		metaRefusal(w, 190, "Error validating access token.")
		return
	}
	switch r.URL.Path {
	case "/meta/me":
		reply(w, 200, obj{"id": "900", "name": "Ada Buyer"})
	case "/meta/900/permissions":
		reply(w, 200, obj{"success": true})
	case "/meta/me/adaccounts":
		// Two pages.
		if q.Get("after") == "" {
			reply(w, 200, obj{"data": []obj{{"account_id": "111", "name": "Shop EU", "account_status": 1, "currency": "EUR", "timezone_name": "Europe/Berlin"}},
				"paging": obj{"next": "more", "cursors": obj{"after": "p2"}}})
			return
		}
		reply(w, 200, obj{"data": []obj{{"account_id": "222", "name": "Shop Japan", "account_status": 3, "currency": "JPY", "timezone_name": "Asia/Tokyo"}}})
	case "/meta/act_111/campaigns", "/meta/act_222/campaigns":
		list := []obj{}
		for _, c := range []obj{
			{"id": "11", "name": "Spring Sale", "effective_status": "ACTIVE", "objective": "OUTCOME_SALES", "daily_budget": "5000"},
			{"id": "12", "name": "By Ad Set", "effective_status": "PAUSED", "objective": "OUTCOME_LEADS"},
		} {
			f.mu.Lock()
			gone := f.gone[c["id"].(string)]
			f.mu.Unlock()
			if !gone {
				list = append(list, c)
			}
		}
		reply(w, 200, obj{"data": list})
	case "/meta/act_111/insights", "/meta/act_222/insights":
		var window struct{ Since, Until string }
		if json.Unmarshal([]byte(q.Get("time_range")), &window) != nil || q.Get("level") != "campaign" || q.Get("time_increment") != "1" {
			metaRefusal(w, 100, "Invalid parameter")
			return
		}
		list := []obj{}
		eachDay(window.Since, window.Until, func(day string) {
			list = append(list, obj{"campaign_id": "11", "campaign_name": "Spring Sale", "date_start": day, "date_stop": day, "spend": strconv.Itoa(spend) + ".25", "impressions": "1000", "clicks": "20",
				"results": []obj{{"indicator": "actions:purchase", "values": []obj{{"value": "2", "attribution_windows": []string{"default"}}}}}})
		})
		reply(w, 200, obj{"data": list})
	default:
		metaRefusal(w, 803, "Unknown object")
	}
}

func eachDay(since, until string, visit func(string)) {
	from, _ := time.Parse(time.DateOnly, since)
	to, _ := time.Parse(time.DateOnly, until)
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		visit(d.Format(time.DateOnly))
	}
}

func (f *fakeNetworks) google(w http.ResponseWriter, r *http.Request, spend int) {
	if r.URL.Path == "/google/token" {
		_ = r.ParseForm()
		switch {
		case r.PostForm.Get("client_secret") != "google-secret":
			reply(w, 401, obj{"error": "invalid_client", "error_description": "The secret google-secret-typo is wrong"})
		case r.PostForm.Get("code") == "google-code" && len(r.PostForm.Get("code_verifier")) > 40:
			claims := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"g-1","email":"buyer@example.com"}`))
			reply(w, 200, obj{"access_token": "google-1", "refresh_token": "google-refresh", "expires_in": 3600, "id_token": "e30." + claims + ".sig", "scope": "openid https://www.googleapis.com/auth/adwords"})
		case r.PostForm.Get("refresh_token") == "google-refresh":
			f.mu.Lock()
			f.refreshes++
			n := f.refreshes + 1
			f.mu.Unlock()
			reply(w, 200, obj{"access_token": fmt.Sprintf("google-%d", n), "expires_in": 3600})
		default:
			reply(w, 400, obj{"error": "invalid_grant", "error_description": "Bad Request"})
		}
		return
	}
	if r.URL.Path == "/google/revoke" {
		reply(w, 200, obj{})
		return
	}
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer google-") || r.Header.Get("developer-token") != "developer-1" {
		reply(w, 401, obj{"error": obj{"code": 401, "message": "Request had invalid authentication credentials.", "status": "UNAUTHENTICATED"}})
		return
	}
	if r.URL.Path == "/google/customers:listAccessibleCustomers" {
		reply(w, 200, obj{"resourceNames": []string{"customers/500", "customers/600", "customers/700"}})
		return
	}
	var body struct{ Query, PageToken string }
	_ = json.NewDecoder(r.Body).Decode(&body)
	manager := r.Header.Get("login-customer-id")
	switch {
	case strings.Contains(body.Query, "FROM customer_client") && manager == "500":
		if body.PageToken == "" {
			reply(w, 200, obj{"results": []obj{{"customerClient": obj{"id": "501", "descriptiveName": "Search", "currencyCode": "USD", "timeZone": "America/Toronto", "status": "ENABLED"}}}, "nextPageToken": "2"})
			return
		}
		reply(w, 200, obj{"results": []obj{{"customerClient": obj{"id": "502", "descriptiveName": "Old", "currencyCode": "USD", "timeZone": "America/Toronto", "status": "CANCELED"}}}})
	case strings.HasSuffix(body.Query, "FROM customer"):
		if strings.Contains(r.URL.Path, "/customers/700/") {
			reply(w, 403, obj{"error": obj{"code": 403, "message": "The caller does not have permission", "status": "PERMISSION_DENIED",
				"details": []obj{{"errors": []obj{{"message": "The customer account can't be accessed because it is not yet enabled or has been deactivated.", "errorCode": obj{"authorizationError": "CUSTOMER_NOT_ENABLED"}}}}}}})
			return
		}
		if strings.Contains(r.URL.Path, "/customers/500/") {
			reply(w, 200, obj{"results": []obj{{"customer": obj{"id": "500", "descriptiveName": "Agency", "currencyCode": "USD", "timeZone": "America/Toronto", "manager": true}}}})
			return
		}
		reply(w, 200, obj{"results": []obj{{"customer": obj{"id": "600", "descriptiveName": "Own", "currencyCode": "EUR", "timeZone": "Europe/Berlin"}}}})
	case strings.Contains(body.Query, "campaign_budget.amount_micros"):
		if strings.Contains(r.URL.Path, "/501/") != (manager == "500") {
			reply(w, 403, obj{"error": obj{"code": 403, "message": "User doesn't have permission to access customer.", "status": "PERMISSION_DENIED"}})
			return
		}
		reply(w, 200, obj{"results": []obj{{"campaign": obj{"id": "51", "name": "Brand Search", "status": "ENABLED", "primaryStatus": "ELIGIBLE", "advertisingChannelType": "SEARCH"},
			"campaignBudget": obj{"amountMicros": "25000000", "period": "DAILY"}}}})
	case strings.Contains(body.Query, "segments.date BETWEEN"):
		parts := strings.Split(body.Query, "'")
		list := []obj{}
		eachDay(parts[1], parts[3], func(day string) {
			list = append(list, obj{"campaign": obj{"id": "51", "name": "Brand Search"}, "segments": obj{"date": day},
				"metrics": obj{"costMicros": strconv.Itoa(spend * 1_000_000), "impressions": "500", "clicks": "30", "conversions": 1.5}})
		})
		reply(w, 200, obj{"results": list})
	default:
		reply(w, 400, obj{"error": obj{"code": 400, "message": "Unknown query " + body.Query, "status": "INVALID_ARGUMENT"}})
	}
}

func (f *fakeNetworks) tiktok(w http.ResponseWriter, r *http.Request, spend int) {
	q := r.URL.Query()
	ok := func(data any) { reply(w, 200, obj{"code": 0, "message": "OK", "data": data}) }
	if r.Method == "POST" {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Path == "/tiktok/token" && body["auth_code"] == "tiktok-code" && body["secret"] == "tiktok-secret" {
			ok(obj{"access_token": "tiktok-token", "advertiser_ids": []string{"7001"}, "scope": []int{4}})
			return
		}
		if r.URL.Path == "/tiktok/oauth2/revoke_token/" && body["access_token"] == "tiktok-token" {
			ok(obj{})
			return
		}
		reply(w, 200, obj{"code": 40110, "message": "auth_code is used"})
		return
	}
	if r.Header.Get("Access-Token") != "tiktok-token" {
		reply(w, 200, obj{"code": 40105, "message": "Access token is incorrect or has been revoked."})
		return
	}
	switch r.URL.Path {
	case "/tiktok/user/info/":
		ok(obj{"core_user_id": 4242, "display_name": "Tik Buyer"})
	case "/tiktok/oauth2/advertiser/get/":
		ok(obj{"list": []obj{{"advertiser_id": "7001", "advertiser_name": "Clips"}}})
	case "/tiktok/advertiser/info/":
		ok(obj{"list": []obj{{"advertiser_id": "7001", "name": "Clips", "currency": "USD", "timezone": "America/New_York", "status": "STATUS_ENABLE"}}})
	case "/tiktok/campaign/get/":
		ok(obj{"list": []obj{{"campaign_id": "71", "campaign_name": "Launch", "operation_status": "ENABLE", "secondary_status": "CAMPAIGN_STATUS_ENABLE", "objective_type": "WEB_CONVERSIONS", "budget": 120.5, "budget_mode": "BUDGET_MODE_TOTAL"}},
			"page_info": obj{"page": 1, "total_page": 1}})
	case "/tiktok/report/integrated/get/":
		list := []obj{}
		eachDay(q.Get("start_date"), q.Get("end_date"), func(day string) {
			list = append(list, obj{"dimensions": obj{"campaign_id": "71", "stat_time_day": day + " 00:00:00"},
				"metrics": obj{"campaign_name": "Launch", "spend": strconv.Itoa(spend) + ".5", "impressions": "900", "clicks": "9", "conversion": "0"}})
		})
		if len(list) > 30 {
			reply(w, 200, obj{"code": 40002, "message": "The time span is more than 30 days"})
			return
		}
		ok(obj{"list": list, "page_info": obj{"page": 1, "total_page": 1}})
	default:
		reply(w, 404, obj{})
	}
}

// stateOf reads the state of a sign-in address.
func stateOf(t *testing.T, address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Query().Get("state") == "" {
		t.Fatalf("not a sign-in address: %s", address)
	}
	return u.Query().Get("state")
}
