package advertising

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// meta is Meta's Marketing API: Facebook and Instagram ads.
type meta struct {
	*caller
	at endpoints
}

func (n *meta) signInURL(a app, redirect, state, _ string) string {
	return n.at.signIn + "?" + url.Values{"client_id": {a.id}, "redirect_uri": {redirect}, "state": {state},
		"response_type": {"code"}, "scope": {strings.Join(metaScopes, ",")}}.Encode()
}

// metaScopes are what the workspace asks of Meta: ads to read and manage,
// and the Pages and Instagram accounts ads come from.
var metaScopes = []string{"ads_read", "ads_management", "business_management", "pages_show_list", "pages_read_engagement", "pages_manage_ads", "instagram_basic"}

type metaError struct {
	Error *struct {
		Message string `json:"message"`
		User    string `json:"error_user_msg"`
		Code    int    `json:"code"`
	} `json:"error"`
}

func (n *meta) refused(status int, raw []byte, secrets ...string) error {
	e := &networkError{network: Meta, status: status, message: http.StatusText(status)}
	var b metaError
	if json.Unmarshal(raw, &b) == nil && b.Error != nil {
		e.message = scrub(firstOf(b.Error.User, b.Error.Message, e.message), secrets...)
		e.code = strconv.Itoa(b.Error.Code)
		switch c := b.Error.Code; {
		case c == 190 || c == 102:
			e.signIn = true
		case c == 4 || c == 17 || c == 32 || c == 613 || c >= 80000 && c <= 80014:
			e.wait = time.Hour
		}
	}
	if status == 429 && e.wait == 0 {
		e.wait = time.Hour
	}
	return e
}

func (n *meta) form(ctx context.Context, address string, v url.Values, out any, secrets ...string) error {
	req, err := http.NewRequestWithContext(ctx, "GET", address+"?"+v.Encode(), nil)
	if err != nil {
		return err
	}
	status, _, raw, err := n.send(req, Meta, secrets...)
	if err != nil {
		return err
	}
	if status != 200 {
		return n.refused(status, raw, secrets...)
	}
	return decode(raw, out, Meta)
}

// get reads from the Graph API with a proof that the app holds the token.
func (n *meta) get(ctx context.Context, a app, t token, method, path string, v url.Values, out any) error {
	mac := hmac.New(sha256.New, []byte(a.secret))
	mac.Write([]byte(t.access))
	if v == nil {
		v = url.Values{}
	}
	v.Set("appsecret_proof", hex.EncodeToString(mac.Sum(nil)))
	req, err := http.NewRequestWithContext(ctx, method, n.at.api+path+"?"+v.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+t.access)
	status, _, raw, err := n.send(req, Meta, t.access, a.secret)
	if err != nil {
		return err
	}
	if status != 200 {
		return n.refused(status, raw, t.access, a.secret)
	}
	if out == nil {
		return nil
	}
	return decode(raw, out, Meta)
}

// pages reads a list to its end.
func metaPages[T any](ctx context.Context, n *meta, a app, t token, path string, v url.Values, most int) ([]T, error) {
	out := []T{}
	seen := map[string]bool{}
	for range maxPages {
		var page struct {
			Data   []T `json:"data"`
			Paging struct {
				Next    string `json:"next"`
				Cursors struct {
					After string `json:"after"`
				} `json:"cursors"`
			} `json:"paging"`
		}
		if err := n.get(ctx, a, t, "GET", path, v, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Data...)
		after := page.Paging.Cursors.After
		if page.Paging.Next == "" || after == "" || seen[after] {
			return out, nil
		}
		if len(out) > most {
			break
		}
		seen[after] = true
		v.Set("after", after)
	}
	return nil, errTooMuch
}

func (n *meta) exchange(ctx context.Context, a app, redirect, code, _ string) (token, person, error) {
	type answer struct {
		Access  string `json:"access_token"`
		Expires int64  `json:"expires_in"`
	}
	var short, long answer
	if err := n.form(ctx, n.at.token, url.Values{"client_id": {a.id}, "client_secret": {a.secret}, "redirect_uri": {redirect}, "code": {code}}, &short, a.secret, code); err != nil {
		return token{}, person{}, err
	}
	// The first token lasts an hour or two; this one about 60 days.
	if err := n.form(ctx, n.at.token, url.Values{"grant_type": {"fb_exchange_token"}, "client_id": {a.id}, "client_secret": {a.secret}, "fb_exchange_token": {short.Access}}, &long, a.secret, short.Access); err != nil {
		return token{}, person{}, err
	}
	t := token{access: long.Access, expires: in(long.Expires, n.m.now())}
	if t.access == "" {
		return t, person{}, &networkError{network: Meta, message: "no access was given"}
	}
	var me struct {
		ID   text   `json:"id"`
		Name string `json:"name"`
	}
	if err := n.get(ctx, a, t, "GET", "/me", url.Values{"fields": {"id,name"}}, &me); err != nil {
		return t, person{}, err
	}
	return t, person{string(me.ID), clip(me.Name, 200)}, nil
}

// renew: Meta's tokens last about 60 days and only a person can renew them.
func (n *meta) renew(context.Context, app, token) (token, error) { return token{}, errSignIn }

// metaStatus says what an account's status number means.
var metaStatus = map[int][2]string{1: {"active", ""}, 2: {"limited", "Meta disabled this account"}, 3: {"limited", "Meta has an unpaid bill for this account"},
	7: {"limited", "Meta is reviewing this account"}, 8: {"limited", "Meta is settling this account"}, 9: {"active", "In Meta's payment grace period"},
	100: {"limited", "Meta is closing this account"}, 101: {"closed", "Closed at Meta"}}

func (n *meta) accounts(ctx context.Context, a app, t token) ([]foundAccount, error) {
	type row struct {
		ID       text   `json:"account_id"`
		Name     string `json:"name"`
		Status   int    `json:"account_status"`
		Currency string `json:"currency"`
		Zone     string `json:"timezone_name"`
	}
	list, err := metaPages[row](ctx, n, a, t, "/me/adaccounts", url.Values{"fields": {"account_id,name,account_status,currency,timezone_name"}, "limit": {"200"}}, maxAccounts)
	if err != nil {
		return nil, err
	}
	out := make([]foundAccount, 0, len(list))
	for _, x := range list {
		if err = checkID(Meta, string(x.ID)); err != nil {
			return nil, err
		}
		s, ok := metaStatus[x.Status]
		if !ok {
			s = [2]string{"limited", "Meta does not list this account as active"}
		}
		out = append(out, foundAccount{id: string(x.ID), name: x.Name, currency: currencyOf(x.Currency), zone: zoneOf(x.Zone), status: s[0], note: s[1]})
	}
	return out, nil
}

// metaWhole are the currencies whose budgets Meta counts in whole units;
// it counts every other in hundredths.
var metaWhole = map[string]bool{"CLP": true, "COP": true, "CRC": true, "HUF": true, "ISK": true, "IDR": true, "JPY": true, "KRW": true, "PYG": true, "TWD": true, "VND": true}

func metaBudget(raw text, currency string) (*int64, error) {
	if raw == "" || raw == "0" {
		return nil, nil
	}
	by := int64(10_000)
	if metaWhole[currency] {
		by = 1_000_000
	}
	v, err := micros(string(raw), by)
	return &v, err
}

func metaState(s string) string {
	switch s {
	case "ACTIVE":
		return "running"
	case "PAUSED", "CAMPAIGN_PAUSED", "ADSET_PAUSED":
		return "paused"
	case "IN_PROCESS", "PENDING_REVIEW":
		return "review"
	case "DELETED", "ARCHIVED":
		return "removed"
	}
	return "attention"
}

func (n *meta) campaigns(ctx context.Context, a app, t token, x foundAccount) ([]foundCampaign, error) {
	type row struct {
		ID        text   `json:"id"`
		Name      string `json:"name"`
		State     string `json:"effective_status"`
		Objective string `json:"objective"`
		Daily     text   `json:"daily_budget"`
		Total     text   `json:"lifetime_budget"`
	}
	list, err := metaPages[row](ctx, n, a, t, "/act_"+x.id+"/campaigns", url.Values{"fields": {"id,name,effective_status,objective,daily_budget,lifetime_budget"}, "limit": {"200"}}, maxCampaigns)
	if err != nil {
		return nil, err
	}
	out := make([]foundCampaign, 0, len(list))
	for _, r := range list {
		c := foundCampaign{id: string(r.ID), name: r.Name, state: metaState(r.State), networkState: r.State, objective: r.Objective}
		if c.budget, err = metaBudget(r.Daily, x.currency); err != nil {
			return nil, err
		}
		if c.budget != nil {
			c.budgetKind = "daily"
		} else if c.budget, err = metaBudget(r.Total, x.currency); err != nil {
			return nil, err
		} else if c.budget != nil {
			c.budgetKind = "total"
		}
		out = append(out, c)
	}
	return out, nil
}

func (n *meta) days(ctx context.Context, a app, t token, x foundAccount, since, until time.Time) ([]foundDay, error) {
	type row struct {
		Campaign    text   `json:"campaign_id"`
		Name        string `json:"campaign_name"`
		Day         string `json:"date_start"`
		Spend       text   `json:"spend"`
		Impressions text   `json:"impressions"`
		Clicks      text   `json:"clicks"`
		// Results are what the campaign's objective counts, as Ads Manager
		// shows them.
		Results []struct {
			Values []struct {
				Value text `json:"value"`
			} `json:"values"`
		} `json:"results"`
	}
	window, _ := json.Marshal(map[string]string{"since": since.Format(time.DateOnly), "until": until.Format(time.DateOnly)})
	list, err := metaPages[row](ctx, n, a, t, "/act_"+x.id+"/insights", url.Values{"level": {"campaign"}, "time_increment": {"1"}, "time_range": {string(window)},
		"use_account_attribution_setting": {"true"}, "fields": {"campaign_id,campaign_name,spend,impressions,clicks,results"}, "limit": {"500"}}, maxDays)
	if err != nil {
		return nil, err
	}
	out := make([]foundDay, 0, len(list))
	for _, r := range list {
		d := foundDay{campaign: string(r.Campaign), name: r.Name, day: r.Day, impressions: count(string(r.Impressions)), clicks: count(string(r.Clicks))}
		if d.spend, err = micros(string(r.Spend), 1_000_000); err != nil {
			return nil, err
		}
		for _, res := range r.Results {
			if len(res.Values) > 0 {
				d.results += number(string(res.Values[0].Value))
			}
		}
		out = append(out, d)
	}
	return out, nil
}

func (n *meta) revoke(ctx context.Context, a app, t token, p person) error {
	if err := checkID(Meta, p.id); err != nil {
		return err
	}
	return n.get(ctx, a, t, "DELETE", "/"+p.id+"/permissions", nil, nil)
}
