package advertising

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// google is the Google Ads API over REST.
type google struct {
	*caller
	at endpoints
}

func (n *google) signInURL(a app, redirect, state, challenge string) string {
	// Google sends a refresh token only when it asks for consent again.
	return n.at.signIn + "?" + url.Values{"client_id": {a.id}, "redirect_uri": {redirect}, "state": {state}, "response_type": {"code"},
		"scope": {"openid email https://www.googleapis.com/auth/adwords https://www.googleapis.com/auth/datamanager"}, "access_type": {"offline"}, "prompt": {"consent"},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}}.Encode()
}

type googleToken struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Expires int64  `json:"expires_in"`
	ID      string `json:"id_token"`
	Scope   string `json:"scope"`
	Error   string `json:"error"`
	About   string `json:"error_description"`
}

func (n *google) grant(ctx context.Context, v url.Values, secrets ...string) (googleToken, error) {
	var out googleToken
	req, err := http.NewRequestWithContext(ctx, "POST", n.at.token, strings.NewReader(v.Encode()))
	if err != nil {
		return out, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	status, _, raw, err := n.send(req, Google, secrets...)
	if err != nil {
		return out, err
	}
	_ = json.Unmarshal(raw, &out)
	if status != 200 || out.Access == "" {
		return out, &networkError{network: Google, status: status, code: clip(out.Error, 60), signIn: out.Error == "invalid_grant",
			message: scrub(firstOf(out.About, http.StatusText(status), "no access was given"), secrets...)}
	}
	return out, nil
}

func (n *google) exchange(ctx context.Context, a app, redirect, code, verifier string) (token, person, error) {
	g, err := n.grant(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}, "code_verifier": {verifier},
		"client_id": {a.id}, "client_secret": {a.secret}}, a.secret, code, verifier)
	if err != nil {
		return token{}, person{}, err
	}
	if g.Refresh == "" {
		return token{}, person{}, &networkError{network: Google, message: "no lasting access was given; sign in again and allow everything that is asked"}
	}
	if g.Scope != "" && !strings.Contains(g.Scope, "adwords") {
		return token{}, person{}, &networkError{network: Google, message: "access to Google Ads was not ticked; sign in again and allow it"}
	}
	// The ID token came straight from Google over TLS, for this request,
	// so its signature does not need checking (OpenID Connect Core 3.1.3.7).
	var claims struct {
		Subject string `json:"sub"`
		Email   string `json:"email"`
	}
	if parts := strings.Split(g.ID, "."); len(parts) == 3 {
		if raw, err := base64.RawURLEncoding.DecodeString(parts[1]); err == nil {
			_ = json.Unmarshal(raw, &claims)
		}
	}
	return token{g.Access, g.Refresh, in(g.Expires, n.m.now())}, person{clip(claims.Subject, 200), clip(claims.Email, 200)}, nil
}

func (n *google) renew(ctx context.Context, a app, t token) (token, error) {
	if t.refresh == "" {
		return t, errSignIn
	}
	g, err := n.grant(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {t.refresh}, "client_id": {a.id}, "client_secret": {a.secret}}, a.secret, t.refresh)
	if err != nil {
		return t, err
	}
	return token{g.Access, firstOf(g.Refresh, t.refresh), in(g.Expires, n.m.now())}, nil
}

func (n *google) call(ctx context.Context, a app, t token, method, path, manager string, body, out any) error {
	raw := []byte(nil)
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, n.at.api+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+t.access)
	req.Header.Set("developer-token", a.developer)
	if manager != "" {
		req.Header.Set("login-customer-id", manager)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	status, _, answer, err := n.send(req, Google, t.access, a.developer)
	if err != nil {
		return err
	}
	if status != 200 {
		return n.refused(status, answer, t.access, a.developer)
	}
	return decode(answer, out, Google)
}

func (n *google) refused(status int, raw []byte, secrets ...string) error {
	e := &networkError{network: Google, status: status, message: http.StatusText(status), signIn: status == 401}
	var b struct {
		Error *struct {
			Message string `json:"message"`
			Status  string `json:"status"`
			Details []struct {
				Errors []struct {
					Message string            `json:"message"`
					Code    map[string]string `json:"errorCode"`
				} `json:"errors"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &b) == nil && b.Error != nil {
		e.message, e.code = firstOf(b.Error.Message, e.message), clip(b.Error.Status, 60)
		for _, d := range b.Error.Details {
			for _, x := range d.Errors {
				e.message = firstOf(x.Message, e.message)
				for _, c := range x.Code {
					e.code = clip(c, 60)
				}
			}
		}
	}
	e.message = scrub(e.message, secrets...)
	if status == 429 || e.code == "RESOURCE_EXHAUSTED" || e.code == "RESOURCE_TEMPORARILY_EXHAUSTED" {
		// A day's operations are used up, or too many at once.
		e.wait = time.Hour
	}
	return e
}

type googleText struct {
	Text string `json:"text"`
}

type googleRow struct {
	Conversion struct {
		ID   text   `json:"id"`
		Name string `json:"name"`
	} `json:"conversionAction"`
	Customer struct {
		ID       text   `json:"id"`
		Name     string `json:"descriptiveName"`
		Currency string `json:"currencyCode"`
		Zone     string `json:"timeZone"`
		Manager  bool   `json:"manager"`
		Status   string `json:"status"`
	} `json:"customer"`
	Client struct {
		ID       text   `json:"id"`
		Name     string `json:"descriptiveName"`
		Currency string `json:"currencyCode"`
		Zone     string `json:"timeZone"`
		Status   string `json:"status"`
	} `json:"customerClient"`
	Campaign struct {
		ID      text   `json:"id"`
		Name    string `json:"name"`
		Status  string `json:"status"`
		Primary string `json:"primaryStatus"`
		Channel string `json:"advertisingChannelType"`
	} `json:"campaign"`
	Budget struct {
		Amount   text   `json:"amountMicros"`
		Total    text   `json:"totalAmountMicros"`
		Period   string `json:"period"`
		Shared   bool   `json:"explicitlyShared"`
		Resource string `json:"resourceName"`
	} `json:"campaignBudget"`
	Group struct {
		ID       text   `json:"id"`
		Name     string `json:"name"`
		Status   string `json:"status"`
		Type     string `json:"type"`
		Resource string `json:"resourceName"`
	} `json:"adGroup"`
	Ad struct {
		Status   string `json:"status"`
		Resource string `json:"resourceName"`
		Policy   struct {
			Approval string `json:"approvalStatus"`
			Review   string `json:"reviewStatus"`
		} `json:"policySummary"`
		Ad struct {
			ID     text     `json:"id"`
			Name   string   `json:"name"`
			Type   string   `json:"type"`
			URLs   []string `json:"finalUrls"`
			Search struct {
				Headlines    []googleText `json:"headlines"`
				Descriptions []googleText `json:"descriptions"`
			} `json:"responsiveSearchAd"`
		} `json:"ad"`
	} `json:"adGroupAd"`
	Language struct {
		ID   text   `json:"id"`
		Name string `json:"name"`
	} `json:"languageConstant"`
	Segments struct {
		Date string `json:"date"`
	} `json:"segments"`
	Metrics struct {
		Cost        text `json:"costMicros"`
		Impressions text `json:"impressions"`
		Clicks      text `json:"clicks"`
		Conversions text `json:"conversions"`
		Value       text `json:"conversionsValue"`
	} `json:"metrics"`
}

func (n *google) search(ctx context.Context, a app, t token, customer, manager, query string, most int) ([]googleRow, error) {
	out := []googleRow{}
	next := ""
	for range maxPages {
		body := map[string]string{"query": query}
		if next != "" {
			body["pageToken"] = next
		}
		var page struct {
			Results []googleRow `json:"results"`
			Next    string      `json:"nextPageToken"`
		}
		if err := n.call(ctx, a, t, "POST", "/customers/"+customer+"/googleAds:search", manager, body, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Results...)
		if page.Next == "" || page.Next == next {
			return out, nil
		}
		if len(out) > most {
			break
		}
		next = page.Next
	}
	return nil, errTooMuch
}

func googleAccount(id text, manager, name, currency, zone, status string) foundAccount {
	x := foundAccount{id: string(id), manager: manager, name: firstOf(name, "Account "+string(id)), currency: currencyOf(currency), zone: zoneOf(zone), status: "active"}
	switch status {
	case "CANCELED", "CLOSED":
		x.status, x.note = "closed", "Closed at Google"
	case "SUSPENDED":
		x.status, x.note = "limited", "Google suspended this account"
	}
	return x
}

// accounts are those the person can open and, for manager accounts, those
// they manage.
func (n *google) accounts(ctx context.Context, a app, t token) ([]foundAccount, error) {
	var top struct {
		Names []string `json:"resourceNames"`
	}
	if err := n.call(ctx, a, t, "GET", "/customers:listAccessibleCustomers", "", nil, &top); err != nil {
		return nil, err
	}
	out, seen := []foundAccount{}, map[string]bool{}
	add := func(x foundAccount) error {
		if err := checkID(Google, x.id); err != nil {
			return err
		}
		if !seen[x.id] {
			seen[x.id] = true
			out = append(out, x)
		}
		return nil
	}
	var lastErr error
	for _, name := range top.Names {
		id := strings.TrimPrefix(name, "customers/")
		if err := checkID(Google, id); err != nil {
			return nil, err
		}
		rows, err := n.search(ctx, a, t, id, "", "SELECT customer.id, customer.descriptive_name, customer.currency_code, customer.time_zone, customer.manager, customer.status FROM customer", 1)
		if err != nil {
			// One that is closed or never finished signing up refuses;
			// the others still count.
			var ne *networkError
			if errors.As(err, &ne) && ne.status == 403 {
				lastErr = err
				continue
			}
			return nil, err
		}
		if len(rows) == 0 {
			continue
		}
		c := rows[0].Customer
		if !c.Manager {
			if err = add(googleAccount(c.ID, "", c.Name, c.Currency, c.Zone, c.Status)); err != nil {
				return nil, err
			}
			continue
		}
		rows, err = n.search(ctx, a, t, id, id, "SELECT customer_client.id, customer_client.descriptive_name, customer_client.currency_code, customer_client.time_zone, customer_client.status FROM customer_client WHERE customer_client.manager = FALSE", maxAccounts)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if err = add(googleAccount(r.Client.ID, id, r.Client.Name, r.Client.Currency, r.Client.Zone, r.Client.Status)); err != nil {
				return nil, err
			}
		}
	}
	if len(out) == 0 && lastErr != nil {
		return nil, lastErr
	}
	return out, nil
}

func googleState(status, primary string) string {
	switch status {
	case "PAUSED":
		return "paused"
	case "REMOVED":
		return "removed"
	}
	switch primary {
	case "ENDED":
		return "ended"
	case "PENDING":
		return "review"
	case "NOT_ELIGIBLE", "MISCONFIGURED":
		return "attention"
	}
	return "running"
}

func (n *google) campaigns(ctx context.Context, a app, t token, x foundAccount) ([]foundCampaign, error) {
	rows, err := n.search(ctx, a, t, x.id, x.manager, "SELECT campaign.id, campaign.name, campaign.status, campaign.primary_status, campaign.advertising_channel_type, campaign_budget.amount_micros, campaign_budget.total_amount_micros, campaign_budget.period FROM campaign WHERE campaign.status != 'REMOVED'", maxCampaigns)
	if err != nil {
		return nil, err
	}
	out := make([]foundCampaign, 0, len(rows))
	for _, r := range rows {
		c := foundCampaign{id: string(r.Campaign.ID), name: r.Campaign.Name, state: googleState(r.Campaign.Status, r.Campaign.Primary),
			networkState: firstOf(r.Campaign.Primary, r.Campaign.Status), objective: r.Campaign.Channel}
		amount, kind := r.Budget.Amount, "daily"
		if r.Budget.Period == "CUSTOM_PERIOD" {
			amount, kind = r.Budget.Total, "total"
		}
		if v := count(string(amount)); v > 0 {
			c.budget, c.budgetKind = &v, kind
		}
		out = append(out, c)
	}
	return out, nil
}

func (n *google) days(ctx context.Context, a app, t token, x foundAccount, since, until time.Time) ([]foundDay, error) {
	rows, err := n.search(ctx, a, t, x.id, x.manager, fmt.Sprintf("SELECT campaign.id, campaign.name, segments.date, metrics.cost_micros, metrics.impressions, metrics.clicks, metrics.conversions FROM campaign WHERE segments.date BETWEEN '%s' AND '%s'",
		since.Format(time.DateOnly), until.Format(time.DateOnly)), maxDays)
	if err != nil {
		return nil, err
	}
	out := make([]foundDay, 0, len(rows))
	for _, r := range rows {
		out = append(out, foundDay{campaign: string(r.Campaign.ID), name: r.Campaign.Name, day: r.Segments.Date, spend: count(string(r.Metrics.Cost)),
			impressions: count(string(r.Metrics.Impressions)), clicks: count(string(r.Metrics.Clicks)), results: number(string(r.Metrics.Conversions))})
	}
	return out, nil
}

func (n *google) revoke(ctx context.Context, _ app, t token, _ person) error {
	req, err := http.NewRequestWithContext(ctx, "POST", n.at.revoke, strings.NewReader(url.Values{"token": {firstOf(t.refresh, t.access)}}.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	status, _, raw, err := n.send(req, Google, t.refresh, t.access)
	if err == nil && status != 200 {
		err = n.refused(status, raw, t.refresh, t.access)
	}
	return err
}
