package advertising

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// What a campaign at Meta can be, following Ad Studio's builder. The
// placements Meta took away with v26 (Instagram Explore, Messenger Stories)
// are not here.
var metaObjectives = []Objective{
	{ID: "OUTCOME_LEADS", Name: "Leads", Goals: []Option{{"OFFSITE_CONVERSIONS", "Leads on Your Website"}}, Events: []Option{{"LEAD", "Lead"}, {"COMPLETE_REGISTRATION", "Registration"}, {"CONTACT", "Contact"}}},
	{ID: "OUTCOME_SALES", Name: "Sales", Goals: []Option{{"OFFSITE_CONVERSIONS", "Sales on Your Website"}, {"LINK_CLICKS", "Link Clicks"}},
		Events: []Option{{"PURCHASE", "Purchase"}, {"ADD_TO_CART", "Add to Cart"}, {"INITIATE_CHECKOUT", "Start of Checkout"}, {"ADD_PAYMENT_INFO", "Payment Details Added"}, {"SUBSCRIBE", "Subscription"}}},
	{ID: "OUTCOME_TRAFFIC", Name: "Traffic", Goals: []Option{{"LINK_CLICKS", "Link Clicks"}, {"LANDING_PAGE_VIEWS", "Landing Page Views"}, {"IMPRESSIONS", "Impressions"}, {"REACH", "Reach"}}, Events: []Option{}},
	{ID: "OUTCOME_ENGAGEMENT", Name: "Engagement", Goals: []Option{{"POST_ENGAGEMENT", "Post Engagement"}, {"THRUPLAY", "Whole Video Plays"}}, Events: []Option{}},
	{ID: "OUTCOME_AWARENESS", Name: "Awareness", Goals: []Option{{"REACH", "Reach"}, {"IMPRESSIONS", "Impressions"}, {"THRUPLAY", "Whole Video Plays"}}, Events: []Option{}},
}

var metaForm = NetworkForm{Network: Meta, Objectives: metaObjectives,
	Buttons: []Option{{"LEARN_MORE", "Learn More"}, {"SHOP_NOW", "Shop Now"}, {"SIGN_UP", "Sign Up"}, {"SUBSCRIBE", "Subscribe"}, {"GET_OFFER", "Get Offer"}, {"GET_QUOTE", "Get Quote"}, {"BOOK_TRAVEL", "Book Now"}, {"CONTACT_US", "Contact Us"},
		{"DOWNLOAD", "Download"}, {"APPLY_NOW", "Apply Now"}, {"ORDER_NOW", "Order Now"}, {"WATCH_MORE", "Watch More"}, {"GET_ACCESS", "Get Access"}, {"SEE_MENU", "See Menu"}, {"NO_BUTTON", "No Button"}},
	Placements: []Option{{"facebook:feed", "Facebook Feed"}, {"facebook:story", "Facebook Stories"}, {"facebook:facebook_reels", "Facebook Reels"}, {"facebook:marketplace", "Facebook Marketplace"}, {"facebook:video_feeds", "Facebook Video Feeds"},
		{"facebook:right_hand_column", "Facebook Right Column"}, {"facebook:search", "Facebook Search Results"}, {"facebook:instream_video", "Facebook In-Stream Video"},
		{"instagram:stream", "Instagram Feed"}, {"instagram:story", "Instagram Stories"}, {"instagram:reels", "Instagram Reels"}, {"instagram:profile_feed", "Instagram Profile Feed"}, {"instagram:ig_search", "Instagram Search Results"},
		{"audience_network:classic", "Audience Network"}, {"audience_network:rewarded_video", "Audience Network Rewarded Video"}, {"messenger:messenger_home", "Messenger Inbox"}},
	Special: []Option{{"HOUSING", "Housing"}, {"EMPLOYMENT", "Employment"}, {"FINANCIAL_PRODUCTS_SERVICES", "Financial Products and Services"}, {"ISSUES_ELECTIONS_POLITICS", "Social Issues, Elections or Politics"}},
	Credits: []Option{{"7d_click", "7 days of a click"}, {"1d_click", "1 day of a click"}, {"7d_click_1d_view", "7 days of a click, 1 day of a view"}, {"1d_click_1d_view", "1 day of a click or a view"}},
	Bids:    []Option{{"lowest", "Lowest Cost"}, {"cap", "Cost per Result Goal"}, {"bidcap", "Bid Cap"}},
	Devices: []Option{{"mobile", "Phones"}, {"desktop", "Computers"}}}

var metaBids = map[string]string{"lowest": "LOWEST_COST_WITHOUT_CAP", "cap": "COST_CAP", "bidcap": "LOWEST_COST_WITH_BID_CAP"}

// metaMinor writes millionths as Meta counts budgets.
func metaMinor(v int64, currency string) string {
	by := int64(10_000)
	if metaWhole[currency] {
		by = 1_000_000
	}
	return strconv.FormatInt(v/by, 10)
}

// exact says whether an amount can be written in its currency.
func exact(v int64, currency string) bool {
	if wholeUnits[currency] {
		return v%1_000_000 == 0
	}
	return v%10_000 == 0
}

func has(l []Option, id string) bool {
	return slices.ContainsFunc(l, func(o Option) bool { return o.ID == id })
}

func objectiveOf(l []Objective, id string) Objective {
	if i := slices.IndexFunc(l, func(o Objective) bool { return o.ID == id }); i >= 0 {
		return l[i]
	}
	return Objective{}
}

// readyShared checks what every network with ad sets and pictures needs.
func readyShared(p *Preflight, a Account, d *Draft, form NetworkForm, assets map[string]Asset) {
	o := objectiveOf(form.Objectives, d.Objective)
	if o.ID == "" {
		p.add("error", "goal", "Choose what the campaign is for")
	}
	for _, s := range d.Special {
		if !has(form.Special, s) {
			p.add("error", "goal", "%s is not a special category", s)
		}
	}
	if !has(form.Bids, d.Bid) {
		p.add("error", "budget", "Choose how to bid")
	} else if d.Bid != "lowest" && (d.BidAmount <= 0 || !exact(d.BidAmount, a.Currency)) {
		p.add("error", "budget", "Give the amount to bid")
	}
	if d.CampaignID == "" && d.BudgetAt == "campaign" && (d.Budget <= 0 || !exact(d.Budget, a.Currency)) {
		p.add("error", "budget", "Give the campaign a daily budget")
	}
	if len(d.Sets) == 0 {
		p.add("error", "who", "Add an ad set")
	}
	names := map[string]bool{}
	for _, s := range d.Sets {
		if s.ExternalID != "" {
			continue
		}
		if names[strings.ToLower(s.Name)] {
			p.add("error", "who", "Two ad sets are called %s. Give each its own name", s.Name)
		}
		names[strings.ToLower(s.Name)] = true
		if o.ID != "" && !has(o.Goals, s.Goal) {
			p.add("error", "who", "%s: choose a goal that goes with %s", s.Name, o.Name)
		}
		if d.BudgetAt == "set" && (s.Budget <= 0 || !exact(s.Budget, a.Currency)) {
			p.add("error", "budget", "%s: give it a daily budget", s.Name)
		}
		if len(s.Places) == 0 {
			p.add("error", "who", "%s: choose where people see it", s.Name)
		}
		for _, x := range s.Places {
			if slices.ContainsFunc(s.LeaveOut, func(y Named) bool { return x.ID == y.ID && x.Kind == y.Kind }) {
				p.add("error", "who", "%s: %s is both included and left out", s.Name, x.Name)
			}
		}
		for _, x := range s.Include {
			if slices.ContainsFunc(s.Exclude, func(y Named) bool { return x.ID == y.ID }) {
				p.add("error", "who", "%s: the audience %s is both included and left out", s.Name, x.Name)
			}
		}
		if s.AgeFrom < 18 || s.AgeTo > 65 || s.AgeFrom > s.AgeTo {
			p.add("error", "who", "%s: ages go from 18 to 65", s.Name)
		}
		for _, x := range s.Placements {
			if !has(form.Placements, x) {
				p.add("error", "who", "%s: %s is not a placement any more", s.Name, x)
			}
		}
	}
	if !has(form.Buttons, d.Button) {
		p.add("error", "ads", "Choose the button")
	}
	if len(p.Ads) == 0 {
		p.add("error", "ads", "Tick which picture goes with which text. Each tick is one ad")
	} else if len(p.Ads) > mostAds {
		p.add("error", "ads", "This makes %d ads. At most %d can be made at once", len(p.Ads), mostAds)
	}
	for _, t := range d.Texts {
		if slices.ContainsFunc(d.Pairs, func(x Pair) bool { return x.Text == t.ID }) && t.Text == "" {
			p.add("error", "ads", "A text that is used is empty")
			break
		}
	}
	for _, s := range d.Sets {
		if len(p.Ads) > 0 && !slices.ContainsFunc(p.Ads, func(x PlannedAd) bool { return x.Set == s.ID }) {
			p.add("error", "ads", "%s has no ads", s.Name)
		}
	}
}

func (n *meta) ready(p *Preflight, a Account, d *Draft, assets map[string]Asset) {
	readyShared(p, a, d, metaForm, assets)
	if d.Page.ID == "" {
		p.add("error", "page", "Choose the Facebook Page the ads come from")
	}
	limited := slices.ContainsFunc(d.Special, func(s string) bool { return s != "ISSUES_ELECTIONS_POLITICS" })
	if len(d.Special) > 0 && len(d.SpecialCountries) == 0 {
		p.add("error", "goal", "Say in which countries the special category applies")
	}
	for _, s := range d.Sets {
		if s.ExternalID != "" {
			continue
		}
		if s.Goal == "OFFSITE_CONVERSIONS" {
			if s.Pixel.ID == "" {
				p.add("error", "who", "%s: choose the pixel that sees the result", s.Name)
			}
			if !has(objectiveOf(metaObjectives, d.Objective).Events, s.Event) {
				p.add("error", "who", "%s: choose what counts as a result", s.Name)
			}
			if !has(metaForm.Credits, s.Credit) {
				p.add("error", "who", "%s: choose within how many days a result counts", s.Name)
			}
		}
		if limited && (s.AgeFrom != 18 || s.AgeTo != 65 || s.Gender != "all" || slices.ContainsFunc(s.Places, func(x Named) bool { return x.Kind == "zip" })) {
			p.add("error", "who", "%s: ads for %s must reach every age and gender, and no single postal codes", s.Name, "a special category")
		}
	}
	tall, small := false, ""
	for _, x := range d.Pictures {
		as := assets[x.Asset]
		if as.ID == "" {
			continue
		}
		if as.Kind == "audio" {
			p.add("error", "ads", "%s is neither a picture nor a video", as.Name)
		}
		if as.Kind == "image" && as.Width > 0 && as.Width < 600 {
			small = as.Name
		}
		tall = tall || as.Kind == "video" || as.Height > as.Width
	}
	switch {
	case small != "":
		p.add("error", "ads", "%s is under 600 pixels wide", small)
	case len(d.Pictures) > 0 && !tall:
		p.add("warning", "ads", "No picture is taller than wide. Stories and Reels show a square one with borders")
	case len(d.Pictures) > 0:
		p.add("ok", "ads", "Pictures fit the placements")
	}
}

func (n *meta) steps(d *Draft, ads []PlannedAd) []Step {
	out := uploads(d, ads)
	if d.CampaignID == "" {
		out = append(out, Step{Key: "campaign", Kind: "campaign", Title: "Make the campaign " + d.Name, Once: true, Level: "campaign"})
	}
	for _, s := range d.Sets {
		if s.ExternalID == "" {
			out = append(out, Step{Key: "set:" + s.ID, Kind: "set", Title: "Make the ad set " + s.Name, Once: true, Level: "set"})
		}
	}
	for _, x := range ads {
		out = append(out, Step{Key: adKey(x), Kind: "ad", Title: "Make the ad " + x.Name, Once: true, Level: "ad"})
	}
	return out
}

// uploads are the steps that send the pictures and videos ads use, each
// once.
func uploads(d *Draft, ads []PlannedAd) []Step {
	out := []Step{}
	seen := map[string]bool{}
	add := func(kind, asset string) {
		if key := "file:" + asset; asset != "" && !seen[key] {
			seen[key] = true
			out = append(out, Step{Key: key, Kind: kind, Title: "Upload the pictures and videos"})
		}
	}
	for _, p := range d.Pictures {
		if slices.ContainsFunc(ads, func(x PlannedAd) bool { return x.Picture == p.ID }) {
			add("file", p.Asset)
			add("file", p.Cover)
		}
	}
	return out
}

// post changes something at the Graph API. What is not text is written as
// JSON.
func (n *meta) post(ctx context.Context, s session, path string, v map[string]any, out any) error {
	form := url.Values{}
	for k, x := range v {
		if t, ok := x.(string); ok {
			form.Set(k, t)
		} else {
			form.Set(k, string(asJSON(x)))
		}
	}
	return n.write(ctx, s, path, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()), out)
}

func (n *meta) write(ctx context.Context, s session, path, kind string, body io.Reader, out any) error {
	mac := hmac.New(sha256.New, []byte(s.app.secret))
	mac.Write([]byte(s.token.access))
	req, err := http.NewRequestWithContext(ctx, "POST", n.at.api+path+"?appsecret_proof="+hex.EncodeToString(mac.Sum(nil)), body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.token.access)
	req.Header.Set("Content-Type", kind)
	status, _, raw, err := n.send(req, Meta, s.token.access, s.app.secret)
	if err != nil {
		return err
	}
	if status != 200 {
		return n.refused(status, raw, s.token.access, s.app.secret)
	}
	if out == nil {
		return nil
	}
	return decode(raw, out, Meta)
}

type metaMade struct {
	ID text `json:"id"`
}

func (n *meta) make(ctx context.Context, s session, path string, v map[string]any) (string, error) {
	var made metaMade
	if err := n.post(ctx, s, path, v, &made); err != nil {
		return "", err
	}
	if !idText.MatchString(string(made.ID)) {
		return "", errors.New("Meta did not say what it made")
	}
	return string(made.ID), nil
}

func (n *meta) take(ctx context.Context, w *work) (string, error) {
	d, key := w.job.Data.Draft, w.step.Key
	account := "/act_" + w.x.id
	campaign := firstOf(d.CampaignID, w.made("campaign"))
	switch w.step.Kind {
	case "file":
		return n.file(ctx, w, strings.TrimPrefix(key, "file:"))
	case "campaign":
		v := map[string]any{"name": d.Name, "objective": d.Objective, "status": "PAUSED", "special_ad_categories": append([]string{}, d.Special...)}
		if len(d.SpecialCountries) > 0 {
			v["special_ad_category_country"] = d.SpecialCountries
		}
		if d.BudgetAt == "campaign" {
			v["daily_budget"], v["bid_strategy"] = metaMinor(d.Budget, w.x.currency), metaBids[d.Bid]
		} else {
			v["is_adset_budget_sharing_enabled"] = "false"
		}
		return n.make(ctx, w.s, account+"/campaigns", v)
	case "set":
		i := slices.IndexFunc(d.Sets, func(s AdSet) bool { return "set:"+s.ID == key })
		v, err := n.set(d, d.Sets[i], w.x)
		if err != nil {
			return "", err
		}
		if v["campaign_id"] = campaign; d.CampaignID != "" {
			// The campaign that exists says where the budget is.
			var c struct {
				Daily text   `json:"daily_budget"`
				Total text   `json:"lifetime_budget"`
				Bid   string `json:"bid_strategy"`
			}
			if err = n.get(ctx, w.s.app, w.s.token, "GET", "/"+campaign, url.Values{"fields": {"daily_budget,lifetime_budget,bid_strategy"}}, &c); err != nil {
				return "", err
			}
			if shared := count(string(c.Daily))+count(string(c.Total)) > 0; shared {
				delete(v, "daily_budget")
				delete(v, "bid_strategy")
			} else if v["daily_budget"] == nil {
				return "", bad("This campaign keeps its budgets in the ad sets. Give %s one", d.Sets[i].Name)
			}
		}
		return n.make(ctx, w.s, account+"/adsets", v)
	case "ad":
		i := slices.IndexFunc(w.ads, func(x PlannedAd) bool { return adKey(x) == key })
		if i < 0 {
			return "", bad("The draft no longer has this ad")
		}
		x := w.ads[i]
		set := w.made("set:" + x.Set)
		if set == "" {
			set = d.Sets[slices.IndexFunc(d.Sets, func(s AdSet) bool { return s.ID == x.Set })].ExternalID
		}
		creative, err := n.creative(ctx, w, x)
		if err != nil {
			return "", err
		}
		return n.make(ctx, w.s, account+"/ads", map[string]any{"name": x.Name, "adset_id": set, "creative": creative, "status": "PAUSED"})
	}
	return "", bad("Unknown step %s", w.step.Kind)
}

var metaCredit = map[string][]map[string]any{
	"1d_click":         {{"event_type": "CLICK_THROUGH", "window_days": 1}},
	"7d_click":         {{"event_type": "CLICK_THROUGH", "window_days": 7}},
	"1d_click_1d_view": {{"event_type": "CLICK_THROUGH", "window_days": 1}, {"event_type": "VIEW_THROUGH", "window_days": 1}},
	"7d_click_1d_view": {{"event_type": "CLICK_THROUGH", "window_days": 7}, {"event_type": "VIEW_THROUGH", "window_days": 1}},
}

// set is an ad set as Meta reads it.
func (n *meta) set(d *Draft, s AdSet, x foundAccount) (map[string]any, error) {
	who := map[string]any{"age_min": s.AgeFrom, "age_max": s.AgeTo}
	broaden := 0
	if s.Broaden {
		broaden = 1
	}
	who["targeting_automation"] = map[string]int{"advantage_audience": broaden}
	switch s.Gender {
	case "men":
		who["genders"] = []int{1}
	case "women":
		who["genders"] = []int{2}
	}
	places := func(l []Named) map[string]any {
		out := map[string]any{}
		kinds := map[string]string{"country": "countries", "region": "regions", "city": "cities", "market": "geo_markets", "zip": "zips"}
		for _, p := range l {
			k := kinds[p.Kind]
			if k == "" || p.Kind == "country" {
				had, _ := out["countries"].([]string)
				out["countries"] = append(had, strings.ToUpper(p.ID))
				continue
			}
			v := map[string]any{"key": p.ID}
			if p.Kind == "city" && p.Radius > 0 {
				v["radius"], v["distance_unit"] = p.Radius, map[string]string{"mile": "mile"}[p.Unit]
				if p.Unit != "mile" {
					v["distance_unit"] = "kilometer"
				}
			}
			had, _ := out[k].([]map[string]any)
			out[k] = append(had, v)
		}
		return out
	}
	who["geo_locations"] = places(s.Places)
	if len(s.LeaveOut) > 0 {
		who["excluded_geo_locations"] = places(s.LeaveOut)
	}
	ids := func(l []Named) []map[string]string {
		out := []map[string]string{}
		for _, v := range l {
			out = append(out, map[string]string{"id": v.ID})
		}
		return out
	}
	if len(s.Include) > 0 {
		who["custom_audiences"] = ids(s.Include)
	}
	if len(s.Exclude) > 0 {
		who["excluded_custom_audiences"] = ids(s.Exclude)
	}
	if len(s.Interests) > 0 {
		who["flexible_spec"] = []map[string]any{{"interests": ids(s.Interests)}}
	}
	if len(s.Languages) > 0 {
		l := []int64{}
		for _, v := range s.Languages {
			l = append(l, count(v.ID))
		}
		who["locales"] = l
	}
	if len(s.Devices) == 1 {
		who["device_platforms"] = s.Devices
	}
	if len(s.Placements) > 0 {
		platforms := []string{}
		for _, v := range s.Placements {
			platform, position, _ := strings.Cut(v, ":")
			if !slices.Contains(platforms, platform) {
				platforms = append(platforms, platform)
			}
			had, _ := who[platform+"_positions"].([]string)
			who[platform+"_positions"] = append(had, position)
		}
		who["publisher_platforms"] = platforms
	}
	v := map[string]any{"name": s.Name, "status": "PAUSED", "billing_event": "IMPRESSIONS", "optimization_goal": s.Goal, "targeting": who}
	if s.Goal == "OFFSITE_CONVERSIONS" {
		v["promoted_object"] = map[string]string{"pixel_id": s.Pixel.ID, "custom_event_type": s.Event}
		v["destination_type"], v["attribution_spec"] = "WEBSITE", metaCredit[s.Credit]
	}
	if d.BudgetAt == "set" {
		v["daily_budget"], v["bid_strategy"] = metaMinor(s.Budget, x.currency), metaBids[d.Bid]
	}
	if d.Bid != "lowest" {
		v["bid_amount"] = metaMinor(d.BidAmount, x.currency)
	}
	for k, t := range map[string]string{"start_time": d.Start, "end_time": d.End} {
		if t != "" {
			when, err := at(t, x.zone)
			if err != nil {
				return nil, err
			}
			v[k] = when.UTC().Format("2006-01-02T15:04:05Z")
		}
	}
	return v, nil
}

// creative is what an ad shows.
func (n *meta) creative(ctx context.Context, w *work, x PlannedAd) (map[string]any, error) {
	d := w.job.Data.Draft
	t := d.Texts[slices.IndexFunc(d.Texts, func(v AdText) bool { return v.ID == x.Text })]
	p := d.Pictures[slices.IndexFunc(d.Pictures, func(v AdPicture) bool { return v.ID == x.Picture })]
	a, err := w.m.asset(ctx, p.Asset)
	if err != nil {
		return nil, conflict("A picture was removed from the library")
	}
	button := map[string]any{"type": firstOf(d.Button, "LEARN_MORE"), "value": map[string]string{"link": d.Link}}
	story := map[string]any{"page_id": d.Page.ID}
	if d.Instagram.ID != "" {
		story["instagram_user_id"] = d.Instagram.ID
	}
	file := w.made("file:" + p.Asset)
	if a.Kind == "video" {
		v := map[string]any{"video_id": file, "message": t.Text, "title": t.Headline, "call_to_action": button}
		if t.Description != "" {
			v["link_description"] = t.Description
		}
		if cover := w.made("file:" + p.Cover); p.Cover != "" && cover != "" {
			v["image_hash"] = cover
		} else {
			covers, err := n.covers(ctx, w.s, file)
			if err != nil {
				return nil, err
			}
			if len(covers) == 0 {
				return nil, &later{time.Minute, "Meta is still making the video's cover"}
			}
			v["image_url"] = covers[0]
		}
		story["video_data"] = v
	} else {
		v := map[string]any{"image_hash": file, "link": d.Link, "message": t.Text, "name": t.Headline, "call_to_action": button}
		if t.Description != "" {
			v["description"] = t.Description
		}
		story["link_data"] = v
	}
	out := map[string]any{"name": x.Name, "object_story_spec": story}
	if d.Tracking != "" {
		out["url_tags"] = d.Tracking
	}
	if d.Instagram.ID == "" {
		// Instagram shows it as from the Facebook Page, as Ads Manager does.
		out["use_page_actor_override"] = true
	}
	return out, nil
}

// file sends a picture or video of the library. Sending one again does no
// harm: Meta knows a picture by its content, and an unused video is unused.
func (n *meta) file(ctx context.Context, w *work, id string) (string, error) {
	a, err := w.m.asset(ctx, id)
	if err != nil {
		return "", conflict("A picture was removed from the library")
	}
	account := "/act_" + w.x.id
	if a.Kind != "video" {
		b, _, err := w.m.jpegOrPNG(ctx, a)
		if err != nil {
			return "", err
		}
		var made struct {
			Images map[string]struct {
				Hash string `json:"hash"`
			} `json:"images"`
		}
		if err = n.post(ctx, w.s, account+"/adimages", map[string]any{"bytes": base64.StdEncoding.EncodeToString(b)}, &made); err != nil {
			return "", err
		}
		for _, x := range made.Images {
			if x.Hash != "" {
				return x.Hash, nil
			}
		}
		return "", errors.New("Meta did not take the picture")
	}
	video := w.step.Result
	if video == "" {
		if video, err = n.video(ctx, w, a); err != nil {
			return "", err
		}
		// Kept before waiting, so that it is not sent twice.
		w.step.Result = video
	}
	var state struct {
		Status struct {
			Video string `json:"video_status"`
		} `json:"status"`
	}
	if err = n.get(ctx, w.s.app, w.s.token, "GET", "/"+video, url.Values{"fields": {"status"}}, &state); err != nil {
		return "", err
	}
	switch state.Status.Video {
	case "ready":
		return video, nil
	case "error":
		w.step.Result = ""
		return "", bad("Meta could not read the video %s", a.Name)
	}
	return "", &later{30 * time.Second, "Meta is preparing the video " + a.Name}
}

func (n *meta) video(ctx context.Context, w *work, a Asset) (string, error) {
	f, _, err := w.m.openFile(ctx, a.file)
	if err != nil {
		return "", err
	}
	path := "/act_" + w.x.id + "/advideos"
	var u struct {
		Video   text `json:"video_id"`
		Session text `json:"upload_session_id"`
		From    text `json:"start_offset"`
		To      text `json:"end_offset"`
	}
	if err = n.post(ctx, w.s, path, map[string]any{"upload_phase": "start", "file_size": strconv.FormatInt(a.Size, 10)}, &u); err != nil {
		return "", err
	}
	video, session := string(u.Video), string(u.Session)
	for range 10_000 {
		from, to := count(string(u.From)), count(string(u.To))
		if from >= to {
			if err = n.post(ctx, w.s, path, map[string]any{"upload_phase": "finish", "upload_session_id": session, "title": a.Name}, nil); err != nil {
				return "", err
			}
			if !idText.MatchString(video) {
				return "", errors.New("Meta did not name the video")
			}
			return video, nil
		}
		if to-from > 64<<20 || to > a.Size {
			return "", errors.New("Meta asked for a part of the video that does not exist")
		}
		if _, err = f.Seek(from, io.SeekStart); err != nil {
			return "", err
		}
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		for k, v := range map[string]string{"upload_phase": "transfer", "upload_session_id": session, "start_offset": strconv.FormatInt(from, 10)} {
			_ = mw.WriteField(k, v)
		}
		part, _ := mw.CreateFormFile("video_file_chunk", "chunk")
		if _, err = io.CopyN(part, f, to-from); err != nil {
			return "", err
		}
		_ = mw.Close()
		if err = n.write(ctx, w.s, path, mw.FormDataContentType(), &b, &u); err != nil {
			return "", err
		}
	}
	return "", errTooMuch
}

func (n *meta) covers(ctx context.Context, s session, video string) ([]string, error) {
	var list struct {
		Data []struct {
			URI  string `json:"uri"`
			Best bool   `json:"is_preferred"`
		} `json:"data"`
	}
	if err := n.get(ctx, s.app, s.token, "GET", "/"+video+"/thumbnails", url.Values{"fields": {"uri,is_preferred"}}, &list); err != nil {
		return nil, err
	}
	out := []string{}
	for _, x := range list.Data {
		if x.URI != "" && x.Best {
			out = slices.Insert(out, 0, x.URI)
		} else if x.URI != "" {
			out = append(out, x.URI)
		}
	}
	return out, nil
}

func metaTime(s string) *time.Time {
	for _, f := range []string{"2006-01-02T15:04:05-0700", time.RFC3339} {
		if t, err := time.Parse(f, s); err == nil {
			return &t
		}
	}
	return nil
}

func (n *meta) look(ctx context.Context, w *work) ([]Found, error) {
	d := w.job.Data.Draft
	path, name := "", ""
	switch w.step.Kind {
	case "campaign":
		path, name = "/act_"+w.x.id+"/campaigns", d.Name
	case "set":
		i := slices.IndexFunc(d.Sets, func(s AdSet) bool { return "set:"+s.ID == w.step.Key })
		path, name = "/"+firstOf(d.CampaignID, w.made("campaign"))+"/adsets", d.Sets[i].Name
	case "ad":
		i := slices.IndexFunc(w.ads, func(x PlannedAd) bool { return adKey(x) == w.step.Key })
		if i < 0 {
			return []Found{}, nil
		}
		set := w.made("set:" + w.ads[i].Set)
		if set == "" {
			set = d.Sets[slices.IndexFunc(d.Sets, func(s AdSet) bool { return s.ID == w.ads[i].Set })].ExternalID
		}
		path, name = "/"+set+"/ads", w.ads[i].Name
	default:
		return []Found{}, nil
	}
	type row struct {
		ID   text   `json:"id"`
		Name string `json:"name"`
		At   string `json:"created_time"`
	}
	list, err := metaPages[row](ctx, n, w.s.app, w.s.token, path, url.Values{"fields": {"id,name,created_time"}, "limit": {"200"}}, maxCampaigns)
	if err != nil {
		return nil, err
	}
	out := []Found{}
	for _, x := range list {
		if x.Name == name && idText.MatchString(string(x.ID)) {
			out = append(out, Found{string(x.ID), x.Name, metaTime(x.At)})
		}
	}
	return out, nil
}

func (n *meta) current(ctx context.Context, s session, x foundAccount, level, id string) (live, error) {
	fields := "id,name,status,effective_status,account_id"
	if level != "ad" {
		fields += ",daily_budget,lifetime_budget"
	}
	var r struct {
		ID      text   `json:"id"`
		Name    string `json:"name"`
		Status  string `json:"status"`
		State   string `json:"effective_status"`
		Account text   `json:"account_id"`
		Daily   text   `json:"daily_budget"`
		Total   text   `json:"lifetime_budget"`
	}
	if err := n.get(ctx, s.app, s.token, "GET", "/"+id, url.Values{"fields": {fields}}, &r); err != nil {
		return live{}, err
	}
	if string(r.Account) != x.id {
		return live{}, conflict("This belongs to another ad account")
	}
	l := live{id: id, name: r.Name, state: metaState(firstOf(r.State, r.Status)), budgetKind: "daily"}
	var err error
	if l.budget, err = metaBudget(r.Daily, x.currency); err == nil && l.budget == nil {
		l.budgetKind = "total"
		l.budget, err = metaBudget(r.Total, x.currency)
	}
	return l, err
}

func (n *meta) turn(ctx context.Context, s session, x foundAccount, level, id string, on bool) error {
	if _, err := n.current(ctx, s, x, level, id); err != nil {
		return err
	}
	status := "PAUSED"
	if on {
		status = "ACTIVE"
	}
	return n.post(ctx, s, "/"+id, map[string]any{"status": status}, nil)
}

func (n *meta) setBudget(ctx context.Context, s session, x foundAccount, level, id string, amount int64) error {
	now, err := n.current(ctx, s, x, level, id)
	if err != nil {
		return err
	}
	field := "daily_budget"
	if now.budgetKind == "total" {
		field = "lifetime_budget"
	}
	return n.post(ctx, s, "/"+id, map[string]any{field: metaMinor(amount, x.currency)}, nil)
}

// choices are the account's own things, and Meta's lists, to choose from.
func (n *meta) choices(ctx context.Context, s session, x foundAccount, kind, q, page string) ([]Choice, error) {
	account := "/act_" + x.id
	type row struct {
		ID       text   `json:"id"`
		Key      text   `json:"key"`
		Name     string `json:"name"`
		User     string `json:"username"`
		Category string `json:"category"`
		Subtype  string `json:"subtype"`
		Type     string `json:"type"`
		Country  string `json:"country_name"`
		Region   string `json:"region"`
		Last     string `json:"last_fired_time"`
		Low      int64  `json:"audience_size_lower_bound"`
	}
	out := []Choice{}
	seen := map[string]bool{}
	add := func(id, name, kind, about string) {
		if id != "" && !seen[kind+id] {
			seen[kind+id] = true
			out = append(out, Choice{ID: id, Name: firstOf(clip(name, 200), id), Kind: kind, About: clip(about, 200)})
		}
	}
	read := func(path string, fields string) ([]row, error) {
		return metaPages[row](ctx, n, s.app, s.token, path, url.Values{"fields": {fields}, "limit": {"200"}}, 2000)
	}
	switch kind {
	case "pages":
		// The Pages this account may promote, then every Page of the
		// person who signed in.
		first, err := read(account+"/promote_pages", "id,name,category")
		more, err2 := read("/me/accounts", "id,name,category")
		if err != nil && err2 != nil {
			return nil, err
		}
		for _, r := range append(first, more...) {
			add(string(r.ID), r.Name, "", r.Category)
		}
	case "instagram":
		if page != "" {
			var p struct {
				Connected *row `json:"connected_instagram_account"`
				Business  *row `json:"instagram_business_account"`
			}
			if !idText.MatchString(page) {
				return nil, bad("Choose the Facebook Page first")
			}
			if err := n.get(ctx, s.app, s.token, "GET", "/"+page, url.Values{"fields": {"connected_instagram_account{id,username},instagram_business_account{id,username}"}}, &p); err == nil {
				for _, r := range []*row{p.Business, p.Connected} {
					if r != nil {
						add(string(r.ID), "@"+r.User, "", "Linked to the Page")
					}
				}
			}
		}
		list, err := read(account+"/instagram_accounts", "id,username")
		if err != nil && len(out) == 0 {
			return nil, err
		}
		for _, r := range list {
			add(string(r.ID), "@"+r.User, "", "")
		}
	case "pixels":
		list, err := read(account+"/adspixels", "id,name,last_fired_time")
		if err != nil {
			return nil, err
		}
		for _, r := range list {
			about := "Never saw anything"
			if t := metaTime(r.Last); t != nil {
				about = "Last saw something " + t.UTC().Format("2 January 2006, 15:04") + " UTC"
			}
			add(string(r.ID), r.Name, "", about)
		}
	case "audiences":
		list, err := read(account+"/customaudiences", "id,name,subtype")
		if err != nil {
			return nil, err
		}
		for _, r := range list {
			add(string(r.ID), r.Name, "", strings.ToLower(strings.ReplaceAll(r.Subtype, "_", " ")))
		}
	case "places", "interests", "languages":
		if len([]rune(q)) < 2 {
			return out, nil
		}
		v := url.Values{"q": {q}, "limit": {"25"}}
		switch kind {
		case "places":
			v.Set("type", "adgeolocation")
			v.Set("location_types", `["country","region","city","zip","geo_market"]`)
		case "interests":
			v.Set("type", "adinterest")
		default:
			v.Set("type", "adlocale")
		}
		var list struct {
			Data []row `json:"data"`
		}
		if err := n.get(ctx, s.app, s.token, "GET", "/search", v, &list); err != nil {
			return nil, err
		}
		for _, r := range list.Data {
			switch kind {
			case "places":
				t := r.Type
				if t == "geo_market" {
					t = "market"
				}
				add(string(r.Key), r.Name, t, strings.Trim(strings.Join([]string{r.Region, r.Country}, ", "), ", "))
			case "interests":
				about := ""
				if r.Low > 0 {
					about = fmt.Sprintf("from %d people", r.Low)
				}
				add(string(r.ID), r.Name, "", about)
			default:
				add(string(r.Key), r.Name, "", "")
			}
		}
	default:
		return nil, bad("Meta has no list of %s", clip(kind, 40))
	}
	return out, nil
}

// metaAd is an ad with what it shows.
type metaAd struct {
	ID       text   `json:"id"`
	Name     string `json:"name"`
	State    string `json:"effective_status"`
	Campaign text   `json:"campaign_id"`
	Set      text   `json:"adset_id"`
	Issues   []struct {
		Message string `json:"error_message"`
		Summary string `json:"error_summary"`
	} `json:"issues_info"`
	Review struct {
		Global map[string]string `json:"global"`
	} `json:"ad_review_feedback"`
	Creative struct {
		Title     string `json:"title"`
		Body      string `json:"body"`
		Picture   string `json:"image_url"`
		Thumb     string `json:"thumbnail_url"`
		Hash      string `json:"image_hash"`
		Video     text   `json:"video_id"`
		Button    string `json:"call_to_action_type"`
		LinkTo    string `json:"link_url"`
		StorySpec struct {
			Link struct {
				Link    string `json:"link"`
				Message string `json:"message"`
				Name    string `json:"name"`
				Hash    string `json:"image_hash"`
			} `json:"link_data"`
			Video struct {
				Video   text   `json:"video_id"`
				Title   string `json:"title"`
				Message string `json:"message"`
				Button  struct {
					Value struct {
						Link string `json:"link"`
					} `json:"value"`
				} `json:"call_to_action"`
			} `json:"video_data"`
		} `json:"object_story_spec"`
	} `json:"creative"`
}

func (n *meta) ads(ctx context.Context, s session, x foundAccount) ([]foundSet, []foundAd, error) {
	type set struct {
		ID       text   `json:"id"`
		Name     string `json:"name"`
		State    string `json:"effective_status"`
		Campaign text   `json:"campaign_id"`
		Goal     string `json:"optimization_goal"`
		Daily    text   `json:"daily_budget"`
		Total    text   `json:"lifetime_budget"`
	}
	list, err := metaPages[set](ctx, n, s.app, s.token, "/act_"+x.id+"/adsets", url.Values{"fields": {"id,name,effective_status,campaign_id,optimization_goal,daily_budget,lifetime_budget"}, "limit": {"200"}}, maxCampaigns)
	if err != nil {
		return nil, nil, err
	}
	sets := make([]foundSet, 0, len(list))
	for _, r := range list {
		f := foundSet{id: string(r.ID), campaign: string(r.Campaign), name: r.Name, state: metaState(r.State), networkState: r.State, goal: r.Goal}
		if f.budget, err = metaBudget(r.Daily, x.currency); err != nil {
			return nil, nil, err
		}
		if f.budget != nil {
			f.budgetKind = "daily"
		} else if f.budget, err = metaBudget(r.Total, x.currency); err != nil {
			return nil, nil, err
		} else if f.budget != nil {
			f.budgetKind = "total"
		}
		sets = append(sets, f)
	}
	found, err := metaPages[metaAd](ctx, n, s.app, s.token, "/act_"+x.id+"/ads", url.Values{"fields": {"id,name,effective_status,campaign_id,adset_id,issues_info,ad_review_feedback,creative{title,body,image_url,thumbnail_url,image_hash,video_id,call_to_action_type,link_url,object_story_spec}"}, "limit": {"100"}}, maxCampaigns)
	if err != nil {
		return nil, nil, err
	}
	ads := make([]foundAd, 0, len(found))
	for _, r := range found {
		c, sp := r.Creative, r.Creative.StorySpec
		f := foundAd{id: string(r.ID), campaign: string(r.Campaign), set: string(r.Set), name: r.Name, state: metaState(r.State), networkState: r.State,
			headline: firstOf(c.Title, sp.Link.Name, sp.Video.Title), body: firstOf(c.Body, sp.Link.Message, sp.Video.Message), link: firstOf(c.LinkTo, sp.Link.Link, sp.Video.Button.Value.Link), button: c.Button,
			picture: firstOf(c.Picture, c.Thumb), media: firstOf(string(c.Video), string(sp.Video.Video), c.Hash, sp.Link.Hash)}
		if r.State == "DISAPPROVED" || r.State == "WITH_ISSUES" {
			for k, v := range r.Review.Global {
				f.message = firstOf(f.message, v, k)
			}
			for _, i := range r.Issues {
				f.message = firstOf(f.message, i.Message, i.Summary)
			}
		}
		ads = append(ads, f)
	}
	return sets, ads, nil
}

type metaAction struct {
	Type  string `json:"action_type"`
	Value text   `json:"value"`
}

// metaCount is the number of an action. Meta reports a purchase or lead both
// as its pixel saw it and in general, so they are never added together.
func metaCount(list []metaAction, types ...string) float64 {
	for _, t := range types {
		sum, found := 0.0, false
		for _, a := range list {
			if a.Type == t {
				sum, found = sum+number(string(a.Value)), true
			}
		}
		if found {
			return sum
		}
	}
	return 0
}

func (n *meta) adDays(ctx context.Context, s session, x foundAccount, since, until time.Time) ([]foundAdDay, error) {
	type row struct {
		Ad          text         `json:"ad_id"`
		Day         string       `json:"date_start"`
		Spend       text         `json:"spend"`
		Impressions text         `json:"impressions"`
		Reach       text         `json:"reach"`
		Clicks      text         `json:"clicks"`
		LinkClicks  text         `json:"inline_link_clicks"`
		Engagement  text         `json:"inline_post_engagement"`
		Outbound    []metaAction `json:"outbound_clicks"`
		Actions     []metaAction `json:"actions"`
		Values      []metaAction `json:"action_values"`
		Thru        []metaAction `json:"video_thruplay_watched_actions"`
		P25         []metaAction `json:"video_p25_watched_actions"`
		P50         []metaAction `json:"video_p50_watched_actions"`
		P75         []metaAction `json:"video_p75_watched_actions"`
		P95         []metaAction `json:"video_p95_watched_actions"`
		P100        []metaAction `json:"video_p100_watched_actions"`
		Average     []metaAction `json:"video_avg_time_watched_actions"`
		Results     []struct {
			Values []struct {
				Value text `json:"value"`
			} `json:"values"`
		} `json:"results"`
	}
	window, _ := json.Marshal(map[string]string{"since": day(since), "until": day(until)})
	list, err := metaPages[row](ctx, n, s.app, s.token, "/act_"+x.id+"/insights", url.Values{"level": {"ad"}, "time_increment": {"1"}, "time_range": {string(window)}, "use_account_attribution_setting": {"true"},
		"fields": {"ad_id,spend,impressions,reach,clicks,inline_link_clicks,inline_post_engagement,outbound_clicks,actions,action_values,results,video_thruplay_watched_actions,video_p25_watched_actions,video_p50_watched_actions,video_p75_watched_actions,video_p95_watched_actions,video_p100_watched_actions,video_avg_time_watched_actions"}, "limit": {"500"}}, maxDays)
	if err != nil {
		return nil, err
	}
	out := make([]foundAdDay, 0, len(list))
	for _, r := range list {
		all := func(l []metaAction) int64 {
			sum := 0.0
			for _, a := range l {
				sum += number(string(a.Value))
			}
			return int64(sum)
		}
		f := foundAdDay{ad: string(r.Ad), day: r.Day, Figures: Figures{Impressions: count(string(r.Impressions)), Reach: count(string(r.Reach)), Clicks: count(string(r.Clicks)), LinkClicks: count(string(r.LinkClicks)),
			Outbound: all(r.Outbound), Engagement: count(string(r.Engagement)), Landings: int64(metaCount(r.Actions, "landing_page_view")),
			Leads: metaCount(r.Actions, "offsite_conversion.fb_pixel_lead", "lead"), Purchases: metaCount(r.Actions, "offsite_conversion.fb_pixel_purchase", "purchase"),
			Plays3: int64(metaCount(r.Actions, "video_view")), Thru: all(r.Thru), P25: all(r.P25), P50: all(r.P50), P75: all(r.P75), P95: all(r.P95), P100: all(r.P100)}}
		f.WatchMS = int64(metaCount(r.Average, "video_view") * 1000 * float64(f.Plays3))
		if f.Spend, err = micros(string(r.Spend), 1_000_000); err != nil {
			return nil, err
		}
		f.Value = int64(metaCount(r.Values, "offsite_conversion.fb_pixel_purchase", "purchase") * 1e6)
		for _, v := range r.Results {
			if len(v.Values) > 0 {
				f.Results += number(string(v.Values[0].Value))
			}
		}
		out = append(out, f)
	}
	return out, nil
}

// rankings are how Meta grades ads against others for the same people.
func (n *meta) rankings(ctx context.Context, s session, x foundAccount) (map[string]grade, error) {
	type row struct {
		Ad         text   `json:"ad_id"`
		Quality    string `json:"quality_ranking"`
		Engagement string `json:"engagement_rate_ranking"`
		Conversion string `json:"conversion_rate_ranking"`
		Frequency  text   `json:"frequency"`
	}
	list, err := metaPages[row](ctx, n, s.app, s.token, "/act_"+x.id+"/insights", url.Values{"level": {"ad"}, "date_preset": {"last_7d"}, "fields": {"ad_id,quality_ranking,engagement_rate_ranking,conversion_rate_ranking,frequency"}, "limit": {"500"}}, maxCampaigns)
	out := map[string]grade{}
	for _, r := range list {
		out[string(r.Ad)] = grade{r.Quality, r.Engagement, r.Conversion, often(string(r.Frequency))}
	}
	return out, err
}
