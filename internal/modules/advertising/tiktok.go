package advertising

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// tiktok is TikTok's API for Business.
type tiktok struct {
	*caller
	at endpoints
}

func (n *tiktok) signInURL(a app, redirect, state, _ string) string {
	return n.at.signIn + "?" + url.Values{"app_id": {a.id}, "redirect_uri": {redirect}, "state": {state}}.Encode()
}

// answer reads TikTok's envelope: it answers 200 and says in code whether
// the request worked.
func (n *tiktok) answer(req *http.Request, out any, secrets ...string) error {
	status, _, raw, err := n.send(req, TikTok, secrets...)
	if err != nil {
		return err
	}
	var b struct {
		Code    *int            `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &b) != nil || b.Code == nil {
		if status != 200 {
			e := &networkError{network: TikTok, status: status, message: firstOf(http.StatusText(status), "an error")}
			if status == 429 {
				e.wait = time.Hour
			}
			return e
		}
		return decode([]byte("?"), out, TikTok)
	}
	if *b.Code != 0 {
		e := &networkError{network: TikTok, status: status, code: strconv.Itoa(*b.Code), message: scrub(firstOf(b.Message, "the request was refused"), secrets...)}
		switch *b.Code {
		case 40100, 40133: // too many requests, or a day's allowance
			e.wait = time.Hour
		case 40102, 40104, 40105: // no token, or one that ended or was revoked
			e.signIn = true
		default:
			if *b.Code >= 50000 {
				// A fault of TikTok's own: the request may have worked.
				e.status = 500
			}
		}
		return e
	}
	if out == nil {
		return nil
	}
	return decode(b.Data, out, TikTok)
}

func (n *tiktok) post(ctx context.Context, address string, body map[string]string, out any, secrets ...string) error {
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, "POST", address, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return n.answer(req, out, secrets...)
}

func (n *tiktok) get(ctx context.Context, t token, path string, v url.Values, out any, secrets ...string) error {
	req, err := http.NewRequestWithContext(ctx, "GET", n.at.api+path+"?"+v.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Access-Token", t.access)
	return n.answer(req, out, append(secrets, t.access)...)
}

func (n *tiktok) exchange(ctx context.Context, a app, _, code, _ string) (token, person, error) {
	var g struct {
		Access      string `json:"access_token"`
		Advertisers []text `json:"advertiser_ids"`
	}
	if err := n.post(ctx, n.at.token, map[string]string{"app_id": a.id, "secret": a.secret, "auth_code": code}, &g, a.secret, code); err != nil {
		return token{}, person{}, err
	}
	if g.Access == "" {
		return token{}, person{}, &networkError{network: TikTok, message: "no access was given"}
	}
	// TikTok's token lasts until someone takes it back.
	t := token{access: g.Access}
	var me struct {
		ID    text   `json:"core_user_id"`
		Name  string `json:"display_name"`
		Email string `json:"email"`
	}
	if err := n.get(ctx, t, "/user/info/", url.Values{}, &me); err != nil || me.ID == "" {
		// An app without the scope to say who signed in is told apart by
		// the accounts it was given.
		ids := make([]string, len(g.Advertisers))
		for i, id := range g.Advertisers {
			ids[i] = string(id)
		}
		slices.Sort(ids)
		sum := sha256.Sum256([]byte(strings.Join(ids, ",")))
		return t, person{"accounts-" + hex.EncodeToString(sum[:8]), "TikTok for Business"}, nil
	}
	return t, person{clip(string(me.ID), 200), clip(firstOf(me.Name, me.Email), 200)}, nil
}

func (n *tiktok) renew(context.Context, app, token) (token, error) { return token{}, errSignIn }

func tiktokAccount(status string) (string, string) {
	switch status {
	case "STATUS_ENABLE":
		return "active", ""
	case "STATUS_DISABLE":
		return "closed", "Closed at TikTok"
	case "STATUS_LIMIT":
		return "limited", "TikTok suspended this account"
	}
	if strings.Contains(status, "PENDING") || strings.Contains(status, "WAIT") {
		return "limited", "TikTok is reviewing this account"
	}
	return "limited", "TikTok does not list this account as active"
}

func (n *tiktok) accounts(ctx context.Context, a app, t token) ([]foundAccount, error) {
	var given struct {
		List []struct {
			ID text `json:"advertiser_id"`
		} `json:"list"`
	}
	if err := n.get(ctx, t, "/oauth2/advertiser/get/", url.Values{"app_id": {a.id}, "secret": {a.secret}}, &given, a.secret); err != nil {
		return nil, err
	}
	if len(given.List) > maxAccounts {
		return nil, errTooMuch
	}
	ids := make([]string, 0, len(given.List))
	for _, x := range given.List {
		if err := checkID(TikTok, string(x.ID)); err != nil {
			return nil, err
		}
		ids = append(ids, string(x.ID))
	}
	out := []foundAccount{}
	for part := range slices.Chunk(ids, 100) {
		list, _ := json.Marshal(part)
		var page struct {
			List []struct {
				ID       text   `json:"advertiser_id"`
				Name     string `json:"name"`
				Currency string `json:"currency"`
				Zone     string `json:"timezone"`
				Status   string `json:"status"`
			} `json:"list"`
		}
		if err := n.get(ctx, t, "/advertiser/info/", url.Values{"advertiser_ids": {string(list)}, "fields": {`["advertiser_id","name","currency","timezone","status"]`}}, &page); err != nil {
			return nil, err
		}
		for _, x := range page.List {
			status, note := tiktokAccount(x.Status)
			out = append(out, foundAccount{id: string(x.ID), name: firstOf(x.Name, "Account "+string(x.ID)), currency: currencyOf(x.Currency), zone: zoneOf(x.Zone), status: status, note: note})
		}
	}
	return out, nil
}

type tiktokPage struct {
	Page  int `json:"page"`
	Total int `json:"total_page"`
}

func tiktokState(operation, secondary string) string {
	switch {
	case strings.Contains(secondary, "DELETE"):
		return "removed"
	case operation == "DISABLE" || strings.HasSuffix(secondary, "_DISABLE"):
		return "paused"
	case strings.Contains(secondary, "DENY"), strings.Contains(secondary, "BUDGET_EXCEED"), strings.Contains(secondary, "PUNISH"), strings.Contains(secondary, "NOT_DELIVER"):
		return "attention"
	case strings.Contains(secondary, "AUDIT"):
		return "review"
	}
	return "running"
}

func (n *tiktok) campaigns(ctx context.Context, _ app, t token, x foundAccount) ([]foundCampaign, error) {
	out := []foundCampaign{}
	for page := 1; page <= maxPages; page++ {
		var b struct {
			List []struct {
				ID        text   `json:"campaign_id"`
				Name      string `json:"campaign_name"`
				Operation string `json:"operation_status"`
				Secondary string `json:"secondary_status"`
				Objective string `json:"objective_type"`
				Budget    text   `json:"budget"`
				Mode      string `json:"budget_mode"`
			} `json:"list"`
			Page tiktokPage `json:"page_info"`
		}
		if err := n.get(ctx, t, "/campaign/get/", url.Values{"advertiser_id": {x.id}, "page": {strconv.Itoa(page)}, "page_size": {"1000"}}, &b); err != nil {
			return nil, err
		}
		for _, r := range b.List {
			c := foundCampaign{id: string(r.ID), name: r.Name, state: tiktokState(r.Operation, r.Secondary), networkState: firstOf(r.Secondary, r.Operation), objective: r.Objective}
			kind := map[string]string{"BUDGET_MODE_DAY": "daily", "BUDGET_MODE_DYNAMIC_DAILY_BUDGET": "daily", "BUDGET_MODE_TOTAL": "total"}[r.Mode]
			if kind != "" {
				v, err := micros(string(r.Budget), 1_000_000)
				if err != nil {
					return nil, err
				}
				if v > 0 {
					c.budget, c.budgetKind = &v, kind
				}
			}
			out = append(out, c)
		}
		if page >= b.Page.Total {
			return out, nil
		}
		if len(out) > maxCampaigns {
			break
		}
	}
	return nil, errTooMuch
}

func (n *tiktok) days(ctx context.Context, _ app, t token, x foundAccount, since, until time.Time) ([]foundDay, error) {
	out := []foundDay{}
	for page := 1; page <= maxPages && len(out) <= maxDays; page++ {
		var b struct {
			List []struct {
				Dimensions struct {
					Campaign text   `json:"campaign_id"`
					Day      string `json:"stat_time_day"`
				} `json:"dimensions"`
				Metrics struct {
					Name        string `json:"campaign_name"`
					Spend       text   `json:"spend"`
					Impressions text   `json:"impressions"`
					Clicks      text   `json:"clicks"`
					Conversion  text   `json:"conversion"`
				} `json:"metrics"`
			} `json:"list"`
			Page tiktokPage `json:"page_info"`
		}
		if err := n.get(ctx, t, "/report/integrated/get/", url.Values{"advertiser_id": {x.id}, "report_type": {"BASIC"}, "data_level": {"AUCTION_CAMPAIGN"},
			"dimensions": {`["campaign_id","stat_time_day"]`}, "metrics": {`["campaign_name","spend","impressions","clicks","conversion"]`},
			"start_date": {since.Format(time.DateOnly)}, "end_date": {until.Format(time.DateOnly)}, "page": {strconv.Itoa(page)}, "page_size": {"1000"}}, &b); err != nil {
			return nil, err
		}
		for _, r := range b.List {
			d := foundDay{campaign: string(r.Dimensions.Campaign), name: r.Metrics.Name, day: r.Dimensions.Day, impressions: count(string(r.Metrics.Impressions)),
				clicks: count(string(r.Metrics.Clicks)), results: number(string(r.Metrics.Conversion))}
			if len(d.day) > 10 {
				d.day = d.day[:10]
			}
			var err error
			if d.spend, err = micros(string(r.Metrics.Spend), 1_000_000); err != nil {
				return nil, err
			}
			out = append(out, d)
		}
		if page >= b.Page.Total {
			return out, nil
		}
	}
	return nil, errTooMuch
}

func (n *tiktok) revoke(ctx context.Context, a app, t token, _ person) error {
	return n.post(ctx, n.at.api+"/oauth2/revoke_token/", map[string]string{"app_id": a.id, "secret": a.secret, "access_token": t.access}, nil, a.secret, t.access)
}
