package advertising

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Google: Search campaigns with responsive search ads. A campaign, its
// budget, ad group, keywords and ads are made in one request that Google
// takes whole or not at all; the campaign is paused.
var googleForm = NetworkForm{Network: Google, Objectives: []Objective{{ID: "SEARCH", Name: "Search", Goals: []Option{{"SEARCH", "Google Search"}}, Events: []Option{}}},
	Buttons: []Option{}, Placements: []Option{}, Special: []Option{}, Credits: []Option{}, Devices: []Option{},
	Bids: []Option{{"lowest", "Most Clicks"}, {"conversions", "Most Conversions"}, {"cap", "Cost per Result Goal"}}}

const (
	headlineLength    = 30
	descriptionLength = 90
	pathLength        = 15
)

// googleWide counts characters as Google does: some scripts take two.
func googleWide(s string) int {
	n := 0
	for _, r := range s {
		if n++; r >= 0x1100 && (r <= 0x115f || r >= 0x2e80 && r <= 0xa4cf || r >= 0xac00 && r <= 0xd7a3 || r >= 0xf900 && r <= 0xfaff || r >= 0xfe30 && r <= 0xfe6f || r >= 0xff00 && r <= 0xff60 || r >= 0xffe0 && r <= 0xffe6) {
			n++
		}
	}
	return n
}

func (n *google) ready(p *Preflight, a Account, d *Draft, _ map[string]Asset) {
	p.Ads = []PlannedAd{}
	for i := range d.Search.Ads {
		p.Ads = append(p.Ads, PlannedAd{Name: "Search Ad " + strconv.Itoa(i+1)})
	}
	if d.Objective != "SEARCH" {
		p.add("error", "goal", "Only Search campaigns can be made here")
	}
	if d.CampaignID != "" {
		p.add("error", "goal", "A Google campaign is made whole. Leave out the existing one")
	}
	if d.BudgetAt != "campaign" || d.Budget <= 0 || !exact(d.Budget, a.Currency) {
		p.add("error", "budget", "Give the campaign a daily budget")
	}
	if !has(googleForm.Bids, d.Bid) || d.Bid == "cap" && d.BidAmount <= 0 {
		p.add("error", "budget", "Choose how to bid, with an amount for a goal")
	}
	switch {
	case len(d.Sets) != 1:
		p.add("error", "who", "A Search campaign has one ad group")
	case len(d.Sets[0].Places) == 0:
		p.add("error", "who", "Choose where people see it")
	}
	if len(d.Search.Keywords) == 0 {
		p.add("error", "who", "Add the words people search for")
	}
	for _, k := range d.Search.Keywords {
		if utf8.RuneCountInString(k.Text) > 80 || len(strings.Fields(k.Text)) > 10 {
			p.add("error", "who", "The keyword %s is longer than 10 words", k.Text)
		}
		if slices.ContainsFunc(d.Search.Negatives, func(x Keyword) bool { return x.Text == k.Text }) {
			p.add("error", "who", "%s is both a keyword and left out", k.Text)
		}
	}
	if len(d.Search.Ads) == 0 {
		p.add("error", "ads", "Write an ad")
	}
	for i, x := range d.Search.Ads {
		name := "Ad " + strconv.Itoa(i+1)
		if len(x.Headlines) < 3 || len(x.Descriptions) < 2 {
			p.add("error", "ads", "%s needs 3 to 15 headlines and 2 to 4 descriptions", name)
		}
		for _, h := range x.Headlines {
			if googleWide(h) > headlineLength {
				p.add("error", "ads", "%s: the headline %s is longer than %d characters", name, h, headlineLength)
			}
		}
		for _, t := range x.Descriptions {
			if googleWide(t) > descriptionLength {
				p.add("error", "ads", "%s: a description is longer than %d characters", name, descriptionLength)
			}
		}
		if googleWide(x.Path1) > pathLength || googleWide(x.Path2) > pathLength || x.Path1 == "" && x.Path2 != "" || strings.ContainsAny(x.Path1+x.Path2, " /") {
			p.add("error", "ads", "%s: each part of the shown address is one word of at most %d characters", name, pathLength)
		}
		if len(x.Headlines) >= 3 && len(x.Headlines) < 8 {
			p.add("warning", "ads", "%s: Google finds better mixes with 8 headlines or more", name)
		}
	}
}

func (n *google) steps(d *Draft, _ []PlannedAd) []Step {
	return []Step{{Key: "campaign", Kind: "campaign", Title: "Make the campaign " + d.Name + " with its keywords and ads", Once: true, Level: "campaign"}}
}

type googleMade struct {
	Name string `json:"resourceName"`
}

var lastDigits = regexp.MustCompile(`([0-9]+)$`)

func googleMatch(k Keyword) map[string]string {
	return map[string]string{"text": k.Text, "matchType": strings.ToUpper(k.Match)}
}

func (n *google) take(ctx context.Context, w *work) (string, error) {
	d, base := w.job.Data.Draft, "customers/"+w.x.id
	budget, campaign, group := base+"/campaignBudgets/-1", base+"/campaigns/-2", base+"/adGroups/-3"
	ops := []map[string]any{}
	create := func(kind string, v map[string]any) {
		ops = append(ops, map[string]any{kind: map[string]any{"create": v}})
	}
	create("campaignBudgetOperation", map[string]any{"resourceName": budget, "name": d.Name + " " + w.job.ID[:8], "amountMicros": strconv.FormatInt(d.Budget, 10), "deliveryMethod": "STANDARD", "explicitlyShared": false})
	political := "DOES_NOT_CONTAIN_EU_POLITICAL_ADVERTISING"
	if d.Search.Political {
		political = "CONTAINS_EU_POLITICAL_ADVERTISING"
	}
	c := map[string]any{"resourceName": campaign, "name": d.Name, "status": "PAUSED", "advertisingChannelType": "SEARCH", "campaignBudget": budget, "containsEuPoliticalAdvertising": political,
		"networkSettings": map[string]bool{"targetGoogleSearch": true, "targetSearchNetwork": d.Search.Partners, "targetContentNetwork": false, "targetPartnerSearchNetwork": false}}
	switch d.Bid {
	case "conversions":
		c["maximizeConversions"] = map[string]any{}
	case "cap":
		c["maximizeConversions"] = map[string]any{"targetCpaMicros": strconv.FormatInt(d.BidAmount, 10)}
	default:
		c["targetSpend"] = map[string]any{}
	}
	// Google reads these in the account's own zone, and Search campaigns
	// start and end with a day.
	if d.Start != "" {
		c["startDateTime"] = d.Start[:10] + " 00:00:00"
	}
	if d.End != "" {
		c["endDateTime"] = d.End[:10] + " 23:59:59"
	}
	if d.Tracking != "" {
		c["finalUrlSuffix"] = d.Tracking
	}
	create("campaignOperation", c)
	s := d.Sets[0]
	place := func(l []Named, negative bool) {
		for _, p := range l {
			create("campaignCriterionOperation", map[string]any{"campaign": campaign, "negative": negative, "location": map[string]string{"geoTargetConstant": "geoTargetConstants/" + p.ID}})
		}
	}
	place(s.Places, false)
	place(s.LeaveOut, true)
	for _, l := range s.Languages {
		create("campaignCriterionOperation", map[string]any{"campaign": campaign, "language": map[string]string{"languageConstant": "languageConstants/" + l.ID}})
	}
	for _, k := range d.Search.Negatives {
		create("campaignCriterionOperation", map[string]any{"campaign": campaign, "negative": true, "keyword": googleMatch(k)})
	}
	create("adGroupOperation", map[string]any{"resourceName": group, "name": s.Name, "campaign": campaign, "status": "ENABLED", "type": "SEARCH_STANDARD"})
	for _, k := range d.Search.Keywords {
		create("adGroupCriterionOperation", map[string]any{"adGroup": group, "status": "ENABLED", "keyword": googleMatch(k)})
	}
	texts := func(l []string) []map[string]string {
		out := []map[string]string{}
		for _, t := range l {
			out = append(out, map[string]string{"text": t})
		}
		return out
	}
	for _, a := range d.Search.Ads {
		rsa := map[string]any{"headlines": texts(a.Headlines), "descriptions": texts(a.Descriptions)}
		if a.Path1 != "" {
			rsa["path1"] = a.Path1
		}
		if a.Path2 != "" {
			rsa["path2"] = a.Path2
		}
		create("adGroupAdOperation", map[string]any{"adGroup": group, "status": "ENABLED", "ad": map[string]any{"finalUrls": []string{d.Link}, "responsiveSearchAd": rsa}})
	}
	var out struct {
		Results []struct {
			Campaign googleMade `json:"campaignResult"`
		} `json:"mutateOperationResponses"`
	}
	if err := n.call(ctx, w.s.app, w.s.token, "POST", "/customers/"+w.x.id+"/googleAds:mutate", w.x.manager, map[string]any{"mutateOperations": ops}, &out); err != nil {
		return "", err
	}
	for _, r := range out.Results {
		if id := lastDigits.FindString(r.Campaign.Name); id != "" {
			return id, nil
		}
	}
	return "", errors.New("Google did not say what it made")
}

// quoted is text inside a query to Google.
func quoted(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

func (n *google) look(ctx context.Context, w *work) ([]Found, error) {
	rows, err := n.search(ctx, w.s.app, w.s.token, w.x.id, w.x.manager, "SELECT campaign.id, campaign.name FROM campaign WHERE campaign.name = "+quoted(w.job.Data.Draft.Name)+" AND campaign.status != 'REMOVED'", 100)
	out := []Found{}
	for _, r := range rows {
		out = append(out, Found{ID: string(r.Campaign.ID), Name: r.Campaign.Name})
	}
	return out, err
}

func (n *google) current(ctx context.Context, s session, x foundAccount, level, id string) (live, error) {
	if err := checkID(Google, id); err != nil {
		return live{}, err
	}
	q := map[string]string{
		"campaign": "SELECT campaign.id, campaign.name, campaign.status, campaign.primary_status, campaign_budget.amount_micros, campaign_budget.total_amount_micros, campaign_budget.period, campaign_budget.explicitly_shared, campaign_budget.resource_name FROM campaign WHERE campaign.id = ",
		"set":      "SELECT ad_group.id, ad_group.name, ad_group.status, ad_group.resource_name FROM ad_group WHERE ad_group.id = ",
		"ad":       "SELECT ad_group_ad.ad.id, ad_group_ad.ad.name, ad_group_ad.status, ad_group_ad.resource_name FROM ad_group_ad WHERE ad_group_ad.ad.id = "}[level]
	rows, err := n.search(ctx, s.app, s.token, x.id, x.manager, q+id, 10)
	if err != nil {
		return live{}, err
	}
	if len(rows) == 0 {
		return live{}, conflict("Google no longer has this")
	}
	r := rows[0]
	switch level {
	case "set":
		return live{id: id, name: r.Group.Name, state: googleState(r.Group.Status, ""), resource: r.Group.Resource}, nil
	case "ad":
		return live{id: id, name: r.Ad.Ad.Name, state: googleState(r.Ad.Status, ""), resource: r.Ad.Resource}, nil
	}
	l := live{id: id, name: r.Campaign.Name, state: googleState(r.Campaign.Status, r.Campaign.Primary), resource: "customers/" + x.id + "/campaigns/" + id, budgetKind: "daily", budgetAt: r.Budget.Resource, shared: r.Budget.Shared}
	amount := r.Budget.Amount
	if r.Budget.Period == "CUSTOM_PERIOD" {
		amount, l.budgetKind = r.Budget.Total, "total"
	}
	if v := count(string(amount)); v > 0 {
		l.budget = &v
	}
	return l, nil
}

func (n *google) turn(ctx context.Context, s session, x foundAccount, level, id string, on bool) error {
	now, err := n.current(ctx, s, x, level, id)
	if err != nil {
		return err
	}
	status := "PAUSED"
	if on {
		status = "ENABLED"
	}
	path := map[string]string{"campaign": "campaigns", "set": "adGroups", "ad": "adGroupAds"}[level]
	return n.call(ctx, s.app, s.token, "POST", "/customers/"+x.id+"/"+path+":mutate", x.manager,
		map[string]any{"operations": []any{map[string]any{"updateMask": "status", "update": map[string]string{"resourceName": now.resource, "status": status}}}}, &struct{}{})
}

func (n *google) setBudget(ctx context.Context, s session, x foundAccount, level, id string, amount int64) error {
	now, err := n.current(ctx, s, x, level, id)
	if err != nil {
		return err
	}
	if level != "campaign" || now.budgetAt == "" {
		return conflict("Google keeps budgets with campaigns")
	}
	if now.shared {
		return conflict("Other campaigns share this budget. Change it at Google Ads, where they are all shown")
	}
	field := "amountMicros"
	mask := "amount_micros"
	if now.budgetKind == "total" {
		field, mask = "totalAmountMicros", "total_amount_micros"
	}
	return n.call(ctx, s.app, s.token, "POST", "/customers/"+x.id+"/campaignBudgets:mutate", x.manager,
		map[string]any{"operations": []any{map[string]any{"updateMask": mask, "update": map[string]string{"resourceName": now.budgetAt, field: strconv.FormatInt(amount, 10)}}}}, &struct{}{})
}

// addNegatives keeps a campaign from showing for these searches. Google
// takes one it has already without making another.
func (n *google) addNegatives(ctx context.Context, s session, x foundAccount, campaign string, list []Keyword) error {
	ops := []any{}
	for _, k := range list {
		ops = append(ops, map[string]any{"create": map[string]any{"campaign": "customers/" + x.id + "/campaigns/" + campaign, "negative": true, "keyword": googleMatch(k)}})
	}
	return n.call(ctx, s.app, s.token, "POST", "/customers/"+x.id+"/campaignCriteria:mutate", x.manager, map[string]any{"operations": ops}, &struct{}{})
}

func (n *google) choices(ctx context.Context, s session, x foundAccount, kind, q, _ string) ([]Choice, error) {
	out := []Choice{}
	switch kind {
	case "places":
		if utf8.RuneCountInString(q) < 2 {
			return out, nil
		}
		var b struct {
			List []struct {
				Place struct {
					ID   text   `json:"id"`
					Name string `json:"name"`
					Full string `json:"canonicalName"`
					Type string `json:"targetType"`
				} `json:"geoTargetConstant"`
			} `json:"geoTargetConstantSuggestions"`
		}
		if err := n.call(ctx, s.app, s.token, "POST", "/geoTargetConstants:suggest", x.manager, map[string]any{"locale": "en", "locationNames": map[string]any{"names": []string{q}}}, &b); err != nil {
			return nil, err
		}
		for _, r := range b.List {
			out = append(out, Choice{ID: string(r.Place.ID), Name: clip(r.Place.Name, 200), Kind: strings.ToLower(clip(r.Place.Type, 20)), About: clip(r.Place.Full, 200)})
		}
	case "languages":
		rows, err := n.search(ctx, s.app, s.token, x.id, x.manager, "SELECT language_constant.id, language_constant.name FROM language_constant WHERE language_constant.targetable = TRUE", 1000)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if strings.Contains(strings.ToLower(r.Language.Name), strings.ToLower(q)) {
				out = append(out, Choice{ID: string(r.Language.ID), Name: clip(r.Language.Name, 200)})
			}
		}
	case "pixels":
		rows, err := n.search(ctx, s.app, s.token, x.id, x.manager, "SELECT conversion_action.id, conversion_action.name FROM conversion_action WHERE conversion_action.status = 'ENABLED' AND conversion_action.type = 'WEBPAGE'", 1000)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			out = append(out, Choice{ID: string(r.Conversion.ID), Name: clip(r.Conversion.Name, 200)})
		}
	default:
		return nil, bad("Google has no list of %s", clip(kind, 40))
	}
	return out, nil
}

func (n *google) ads(ctx context.Context, s session, x foundAccount) ([]foundSet, []foundAd, error) {
	rows, err := n.search(ctx, s.app, s.token, x.id, x.manager, "SELECT ad_group.id, ad_group.name, ad_group.status, ad_group.type, campaign.id FROM ad_group WHERE ad_group.status != 'REMOVED' AND campaign.status != 'REMOVED'", maxCampaigns)
	if err != nil {
		return nil, nil, err
	}
	sets := []foundSet{}
	for _, r := range rows {
		sets = append(sets, foundSet{id: string(r.Group.ID), campaign: string(r.Campaign.ID), name: r.Group.Name, state: googleState(r.Group.Status, ""), networkState: r.Group.Status, goal: r.Group.Type})
	}
	if rows, err = n.search(ctx, s.app, s.token, x.id, x.manager, "SELECT ad_group_ad.ad.id, ad_group_ad.ad.name, ad_group_ad.ad.type, ad_group_ad.ad.final_urls, ad_group_ad.ad.responsive_search_ad.headlines, ad_group_ad.ad.responsive_search_ad.descriptions, ad_group_ad.status, ad_group_ad.policy_summary.approval_status, ad_group_ad.policy_summary.review_status, ad_group.id, campaign.id FROM ad_group_ad WHERE ad_group_ad.status != 'REMOVED' AND campaign.status != 'REMOVED'", maxCampaigns); err != nil {
		return nil, nil, err
	}
	ads := []foundAd{}
	for _, r := range rows {
		a := r.Ad.Ad
		f := foundAd{id: string(a.ID), campaign: string(r.Campaign.ID), set: string(r.Group.ID), name: a.Name, state: googleState(r.Ad.Status, ""), networkState: r.Ad.Status}
		texts := []string{}
		for _, h := range a.Search.Headlines {
			texts = append(texts, h.Text)
		}
		f.headline = strings.Join(texts, " | ")
		texts = texts[:0]
		for _, h := range a.Search.Descriptions {
			texts = append(texts, h.Text)
		}
		if f.body = strings.Join(texts, " "); len(a.URLs) > 0 {
			f.link = a.URLs[0]
		}
		f.name = firstOf(f.name, f.headline, strings.ToLower(strings.ReplaceAll(a.Type, "_", " ")), "Ad "+f.id)
		if f.state == "running" {
			switch {
			case r.Ad.Policy.Approval == "DISAPPROVED" || r.Ad.Policy.Approval == "AREA_OF_INTEREST_ONLY":
				f.state, f.networkState, f.message = "attention", r.Ad.Policy.Approval, "Google does not approve this ad"
			case r.Ad.Policy.Review == "REVIEW_IN_PROGRESS" && r.Ad.Policy.Approval == "UNKNOWN":
				f.state, f.networkState = "review", r.Ad.Policy.Review
			}
		}
		ads = append(ads, f)
	}
	return sets, ads, nil
}

func (n *google) adDays(ctx context.Context, s session, x foundAccount, since, until time.Time) ([]foundAdDay, error) {
	rows, err := n.search(ctx, s.app, s.token, x.id, x.manager, fmt.Sprintf("SELECT ad_group_ad.ad.id, segments.date, metrics.cost_micros, metrics.impressions, metrics.clicks, metrics.conversions, metrics.conversions_value FROM ad_group_ad WHERE segments.date BETWEEN '%s' AND '%s'", day(since), day(until)), maxDays)
	if err != nil {
		return nil, err
	}
	out := []foundAdDay{}
	for _, r := range rows {
		c := count(string(r.Metrics.Clicks))
		out = append(out, foundAdDay{ad: string(r.Ad.Ad.ID), day: r.Segments.Date, Figures: Figures{Spend: count(string(r.Metrics.Cost)), Impressions: count(string(r.Metrics.Impressions)), Clicks: c, LinkClicks: c, Outbound: c,
			Results: number(string(r.Metrics.Conversions)), Value: int64(number(string(r.Metrics.Value)) * 1e6)}})
	}
	return out, nil
}

func (n *google) rankings(context.Context, session, foundAccount) (map[string]grade, error) {
	return nil, nil
}
