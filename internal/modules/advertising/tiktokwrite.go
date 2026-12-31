package advertising

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// TikTok stops taking its older way of making sales and lead campaigns on
// 1 January 2027, so those go through Smart+, with every choice still made
// here. Traffic and reach stay on the older one, which TikTok keeps.
var tiktokForm = NetworkForm{Network: TikTok, Objectives: []Objective{
	{ID: "WEB_CONVERSIONS", Name: "Sales", Goals: []Option{{"CONVERT", "Results on Your Website"}},
		Events: []Option{{"SHOPPING", "Purchase"}, {"INITIATE_ORDER", "Start of Checkout"}, {"ON_WEB_CART", "Add to Cart"}, {"ON_WEB_ORDER", "Order Placed"}, {"ON_WEB_DETAIL", "Page Viewed"}}},
	{ID: "LEAD_GENERATION", Name: "Leads", Goals: []Option{{"CONVERT", "Leads on Your Website"}}, Events: []Option{{"FORM", "Form Sent"}, {"ON_WEB_REGISTER", "Registration"}, {"CONSULT", "Contact"}}},
	{ID: "TRAFFIC", Name: "Traffic", Goals: []Option{{"CLICK", "Clicks"}}, Events: []Option{}},
	{ID: "REACH", Name: "Reach", Goals: []Option{{"REACH", "Reach"}}, Events: []Option{}}},
	Buttons: []Option{{"LEARN_MORE", "Learn More"}, {"SHOP_NOW", "Shop Now"}, {"SIGN_UP", "Sign Up"}, {"CONTACT_US", "Contact Us"}, {"APPLY_NOW", "Apply Now"}, {"BOOK_NOW", "Book Now"}, {"GET_QUOTE", "Get Quote"},
		{"SUBSCRIBE", "Subscribe"}, {"DOWNLOAD_NOW", "Download Now"}, {"ORDER_NOW", "Order Now"}, {"VIEW_NOW", "View Now"}, {"READ_MORE", "Read More"}},
	Placements: []Option{{"PLACEMENT_TIKTOK", "TikTok"}, {"PLACEMENT_PANGLE", "Pangle"}, {"PLACEMENT_GLOBAL_APP_BUNDLE", "Other TikTok Apps"}},
	Special:    []Option{{"HOUSING", "Housing"}, {"EMPLOYMENT", "Employment"}, {"CREDIT", "Credit"}},
	Credits:    []Option{}, Bids: []Option{{"lowest", "Lowest Cost"}, {"cap", "Cost per Result Goal"}},
	Devices: []Option{{"IOS", "iPhones"}, {"ANDROID", "Android Phones"}}}

// tiktokSmart says whether an objective goes through Smart+.
func tiktokSmart(objective string) bool {
	return objective == "WEB_CONVERSIONS" || objective == "LEAD_GENERATION"
}

const tiktokText = 100

// tiktokAges are the groups TikTok knows, by their first and last age.
var tiktokAges = []struct {
	from, to int
	id       string
}{{18, 24, "AGE_18_24"}, {25, 34, "AGE_25_34"}, {35, 44, "AGE_35_44"}, {45, 54, "AGE_45_54"}, {55, 65, "AGE_55_100"}}

func (n *tiktok) ready(p *Preflight, a Account, d *Draft, assets map[string]Asset) {
	readyShared(p, a, d, tiktokForm, assets)
	if d.Identity.ID == "" {
		p.add("error", "page", "Choose the TikTok account the ads come from")
	}
	for _, s := range d.Sets {
		if s.ExternalID != "" {
			continue
		}
		if tiktokSmart(d.Objective) {
			if s.Pixel.ID == "" || !has(objectiveOf(tiktokForm.Objectives, d.Objective).Events, s.Event) {
				p.add("error", "who", "%s: choose the pixel and what counts as a result", s.Name)
			}
		}
		if !slices.ContainsFunc(tiktokAges, func(g struct {
			from, to int
			id       string
		}) bool {
			return g.from == s.AgeFrom
		}) || !slices.ContainsFunc(tiktokAges, func(g struct {
			from, to int
			id       string
		}) bool {
			return g.to == s.AgeTo
		}) {
			p.add("error", "who", "%s: TikTok's age groups start at 18, 25, 35, 45 or 55, and end at 24, 34, 44, 54 or 65", s.Name)
		}
		if len(d.Special) > 0 && (s.AgeFrom != 18 || s.AgeTo != 65 || s.Gender != "all") {
			p.add("error", "who", "%s: ads for a special category must reach every age and gender", s.Name)
		}
	}
	for _, x := range d.Pictures {
		if as := assets[x.Asset]; as.ID != "" && as.Kind != "video" {
			p.add("error", "ads", "%s is not a video. TikTok ads are videos", as.Name)
		}
	}
	for _, t := range d.Texts {
		if utf8.RuneCountInString(t.Text) > tiktokText {
			p.add("error", "ads", "A TikTok text has at most %d characters", tiktokText)
			break
		}
	}
	if a.Currency == "USD" && (d.BudgetAt == "campaign" && d.CampaignID == "" && d.Budget < 50_000_000 || d.BudgetAt == "set" && slices.ContainsFunc(d.Sets, func(s AdSet) bool { return s.ExternalID == "" && s.Budget < 20_000_000 })) {
		p.add("error", "budget", "TikTok wants at least 50 USD a day for a campaign, or 20 USD for an ad group")
	}
}

func (n *tiktok) steps(d *Draft, ads []PlannedAd) []Step {
	out := []Step{}
	for _, s := range uploads(d, ads) {
		out = append(out, s)
		id := strings.TrimPrefix(s.Key, "file:")
		// A video without a cover of its own gets TikTok's.
		if slices.ContainsFunc(d.Pictures, func(p AdPicture) bool { return p.Asset == id && p.Cover == "" }) {
			out = append(out, Step{Key: "cover:" + id, Kind: "cover", Title: "Make a cover for the video"})
		}
	}
	if d.CampaignID == "" {
		out = append(out, Step{Key: "campaign", Kind: "campaign", Title: "Make the campaign " + d.Name, Once: true, Level: "campaign"})
	}
	for _, s := range d.Sets {
		if s.ExternalID == "" {
			out = append(out, Step{Key: "set:" + s.ID, Kind: "set", Title: "Make the ad group " + s.Name, Once: true, Level: "set"})
		}
	}
	for _, x := range ads {
		out = append(out, Step{Key: adKey(x), Kind: "ad", Title: "Make the ad " + x.Name, Once: true, Level: "ad"})
	}
	return out
}

// change sends JSON with the sign-in's token.
func (n *tiktok) change(ctx context.Context, s session, path string, body map[string]any, out any) error {
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, "POST", n.at.api+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Access-Token", s.token.access)
	return n.answer(req, out, s.token.access)
}

// onceID is the same for every try of a step, so that TikTok makes it once.
func onceID(job, key string) string {
	sum := sha256.Sum256([]byte(job + "\n" + key))
	return strconv.FormatUint(binary.BigEndian.Uint64(sum[:8])>>1, 10)
}

func decimal(v int64) json.Number {
	s := strconv.FormatInt(v/1_000_000, 10)
	if c := v % 1_000_000 / 10_000; c > 0 {
		s += "." + string([]byte{byte('0' + c/10), byte('0' + c%10)})
	}
	return json.Number(s)
}

func (n *tiktok) take(ctx context.Context, w *work) (string, error) {
	d, key := w.job.Data.Draft, w.step.Key
	smart := tiktokSmart(d.Objective)
	at := ""
	if smart {
		at = "/smart_plus"
	}
	var made struct {
		Campaign text   `json:"campaign_id"`
		Group    text   `json:"adgroup_id"`
		Smart    text   `json:"smart_plus_ad_id"`
		Ads      []text `json:"ad_ids"`
	}
	campaign := firstOf(d.CampaignID, w.made("campaign"))
	body := map[string]any{"advertiser_id": w.x.id, "operation_status": "DISABLE"}
	result := func(id text) (string, error) {
		if !idText.MatchString(string(id)) {
			return "", errors.New("TikTok did not say what it made")
		}
		return string(id), nil
	}
	switch w.step.Kind {
	case "file":
		return n.file(ctx, w, strings.TrimPrefix(key, "file:"))
	case "cover":
		return n.cover(ctx, w, w.made("file:"+strings.TrimPrefix(key, "cover:")))
	case "campaign":
		body["campaign_name"], body["objective_type"], body["request_id"] = d.Name, d.Objective, onceID(w.job.ID, key)
		body["budget_optimize_on"] = d.BudgetAt == "campaign"
		if len(d.Special) > 0 {
			body["special_industries"] = d.Special
		}
		if d.BudgetAt == "campaign" {
			body["budget_mode"], body["budget"] = tiktokMode(smart), decimal(d.Budget)
		} else {
			body["budget_mode"] = "BUDGET_MODE_INFINITE"
		}
		if d.Objective == "WEB_CONVERSIONS" {
			body["sales_destination"] = "WEBSITE"
		}
		if err := n.change(ctx, w.s, at+"/campaign/create/", body, &made); err != nil {
			return "", err
		}
		return result(made.Campaign)
	case "set":
		s := d.Sets[slices.IndexFunc(d.Sets, func(s AdSet) bool { return "set:"+s.ID == key })]
		body["campaign_id"], body["request_id"] = campaign, onceID(w.job.ID, key)
		if err := n.group(body, d, s, w.x, smart); err != nil {
			return "", err
		}
		if err := n.change(ctx, w.s, at+"/adgroup/create/", body, &made); err != nil {
			return "", err
		}
		return result(made.Group)
	case "ad":
		i := slices.IndexFunc(w.ads, func(x PlannedAd) bool { return adKey(x) == key })
		if i < 0 {
			return "", bad("The draft no longer has this ad")
		}
		x := w.ads[i]
		group := w.made("set:" + x.Set)
		if group == "" {
			group = d.Sets[slices.IndexFunc(d.Sets, func(s AdSet) bool { return s.ID == x.Set })].ExternalID
		}
		t := d.Texts[slices.IndexFunc(d.Texts, func(v AdText) bool { return v.ID == x.Text })]
		p := d.Pictures[slices.IndexFunc(d.Pictures, func(v AdPicture) bool { return v.ID == x.Picture })]
		video, cover := w.made("file:"+p.Asset), w.made("cover:"+p.Asset)
		if p.Cover != "" {
			cover = w.made("file:" + p.Cover)
		}
		link := d.Link
		if d.Tracking != "" {
			joint := "?"
			if strings.Contains(link, "?") {
				joint = "&"
			}
			link += joint + d.Tracking
		}
		body["adgroup_id"] = group
		who := map[string]any{"identity_type": d.Identity.Kind, "identity_id": d.Identity.ID}
		if d.Identity.Center != "" {
			who["identity_authorized_bc_id"] = d.Identity.Center
		}
		if smart {
			who["ad_format"], who["video_info"], who["image_info"] = "SINGLE_VIDEO", map[string]string{"video_id": video}, []map[string]string{{"web_uri": cover}}
			body["ad_name"], body["creative_list"] = x.Name, []map[string]any{{"creative_info": who}}
			body["ad_text_list"], body["call_to_action_list"] = []map[string]string{{"ad_text": t.Text}}, []map[string]string{{"call_to_action": d.Button}}
			body["landing_page_url_list"] = []map[string]string{{"landing_page_url": link}}
			if err := n.change(ctx, w.s, at+"/ad/create/", body, &made); err != nil {
				return "", err
			}
			return result(made.Smart)
		}
		who["ad_name"], who["ad_format"], who["video_id"], who["image_ids"] = x.Name, "SINGLE_VIDEO", video, []string{cover}
		who["ad_text"], who["call_to_action"], who["landing_page_url"], who["operation_status"] = t.Text, d.Button, link, "DISABLE"
		delete(body, "operation_status")
		body["creatives"] = []any{who}
		if err := n.change(ctx, w.s, "/ad/create/", body, &made); err != nil {
			return "", err
		}
		if len(made.Ads) == 0 {
			return result("")
		}
		return result(made.Ads[0])
	}
	return "", bad("Unknown step %s", w.step.Kind)
}

func tiktokMode(smart bool) string {
	if smart {
		return "BUDGET_MODE_DYNAMIC_DAILY_BUDGET"
	}
	return "BUDGET_MODE_DAY"
}

// group fills in an ad group. TikTok reads its times in UTC.
func (n *tiktok) group(b map[string]any, d *Draft, s AdSet, x foundAccount, smart bool) error {
	b["adgroup_name"], b["promotion_type"], b["optimization_goal"] = s.Name, "WEBSITE", s.Goal
	if d.Objective == "LEAD_GENERATION" {
		b["promotion_type"], b["promotion_target_type"] = "LEAD_GENERATION", "EXTERNAL_WEBSITE"
	}
	switch s.Goal {
	case "CONVERT":
		b["billing_event"], b["pixel_id"], b["optimization_event"] = "OCPM", s.Pixel.ID, s.Event
	case "REACH":
		b["billing_event"], b["frequency"], b["frequency_schedule"] = "CPM", 3, 7
	default:
		b["billing_event"] = "CPC"
	}
	b["bid_type"] = "BID_TYPE_NO_BID"
	if d.Bid == "cap" {
		b["bid_type"] = "BID_TYPE_CUSTOM"
		if s.Goal == "CONVERT" {
			b["conversion_bid_price"] = decimal(d.BidAmount)
		} else {
			b["bid_price"] = decimal(d.BidAmount)
		}
	}
	if d.BudgetAt == "set" {
		b["budget_mode"], b["budget"] = tiktokMode(smart), decimal(s.Budget)
	} else if !smart {
		b["budget_mode"], b["budget"] = "BUDGET_MODE_INFINITE", 0
	}
	if !smart {
		b["pacing"] = "PACING_MODE_SMOOTH"
	}
	start := n.m.now().Add(5 * time.Minute)
	b["schedule_type"] = "SCHEDULE_FROM_NOW"
	const form = "2006-01-02 15:04:05"
	if d.Start != "" {
		t, err := at(d.Start, x.zone)
		if err != nil {
			return err
		}
		start = t
	}
	b["schedule_start_time"] = start.UTC().Format(form)
	if d.End != "" {
		t, err := at(d.End, x.zone)
		if err != nil {
			return err
		}
		b["schedule_type"], b["schedule_end_time"] = "SCHEDULE_START_END", t.UTC().Format(form)
	}
	b["placement_type"] = "PLACEMENT_TYPE_AUTOMATIC"
	if len(s.Placements) > 0 {
		b["placement_type"], b["placements"] = "PLACEMENT_TYPE_NORMAL", s.Placements
	}
	who := map[string]any{}
	ids := func(key string, l []Named) {
		if len(l) > 0 {
			v := []string{}
			for _, o := range l {
				v = append(v, o.ID)
			}
			who[key] = v
		}
	}
	ids("location_ids", s.Places)
	ids("languages", s.Languages)
	ids("audience_ids", s.Include)
	ids("excluded_audience_ids", s.Exclude)
	ids("interest_category_ids", s.Interests)
	if s.AgeFrom != 18 || s.AgeTo != 65 {
		l := []string{}
		for _, g := range tiktokAges {
			if g.from >= s.AgeFrom && g.to <= s.AgeTo {
				l = append(l, g.id)
			}
		}
		who["age_groups"] = l
	}
	if s.Gender != "all" {
		who["gender"] = map[string]string{"men": "GENDER_MALE", "women": "GENDER_FEMALE"}[s.Gender]
	}
	if len(s.Devices) == 1 {
		who["operating_systems"] = s.Devices
	}
	if smart {
		b["targeting_optimization_mode"] = "MANUAL"
		if s.Broaden {
			b["targeting_optimization_mode"] = "AUTOMATIC"
		}
		b["targeting_spec"] = who
		return nil
	}
	for k, v := range who {
		b[k] = v
	}
	return nil
}

// file sends a video or a cover. TikTok checks it against its MD5.
func (n *tiktok) file(ctx context.Context, w *work, id string) (string, error) {
	a, err := w.m.asset(ctx, id)
	if err != nil {
		return "", conflict("A video was removed from the library")
	}
	path, kind, ending := "/file/image/ad/upload/", "image", "jpg"
	var body io.Reader
	size := int64(0)
	sum := ""
	if a.Kind == "video" {
		path, kind, ending = "/file/video/ad/upload/", "video", fileWords[a.MIME]
		f, _, err := w.m.openFile(ctx, a.file)
		if err != nil {
			return "", err
		}
		h := md5.New()
		if _, err = io.Copy(h, f); err != nil {
			return "", err
		}
		if _, err = f.Seek(0, io.SeekStart); err != nil {
			return "", err
		}
		sum, body, size = hex.EncodeToString(h.Sum(nil)), f, a.Size
	} else {
		b, mime, err := w.m.jpegOrPNG(ctx, a)
		if err != nil {
			return "", err
		}
		h := md5.Sum(b)
		sum, body, size, ending = hex.EncodeToString(h[:]), bytes.NewReader(b), int64(len(b)), fileWords[mime]
	}
	var head bytes.Buffer
	mw := multipart.NewWriter(&head)
	// A name may be used once in an account.
	name := line(a.Name, 60) + "-" + w.job.ID[:8] + "-" + a.ID[:8] + "." + ending
	for _, f := range [][2]string{{"advertiser_id", w.x.id}, {"upload_type", "UPLOAD_BY_FILE"}, {"file_name", name}, {kind + "_signature", sum}} {
		_ = mw.WriteField(f[0], f[1])
	}
	_, _ = mw.CreateFormFile(kind+"_file", "file."+ending)
	tail := "\r\n--" + mw.Boundary() + "--\r\n"
	req, err := http.NewRequestWithContext(ctx, "POST", n.at.api+path, io.MultiReader(&head, body, strings.NewReader(tail)))
	if err != nil {
		return "", err
	}
	req.ContentLength = int64(head.Len()) + size + int64(len(tail))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Access-Token", w.s.token.access)
	var data json.RawMessage
	if err = n.answer(req, &data, w.s.token.access); err != nil {
		return "", err
	}
	return tiktokFile(data)
}

// tiktokFile reads what an upload is called: a video comes in a list.
func tiktokFile(data json.RawMessage) (string, error) {
	type file struct {
		Video string `json:"video_id"`
		Image string `json:"image_id"`
	}
	list := []file{}
	if json.Unmarshal(data, &list) != nil {
		var one file
		if err := decode(data, &one, TikTok); err != nil {
			return "", err
		}
		list = append(list, one)
	}
	if len(list) == 0 || firstOf(list[0].Video, list[0].Image) == "" {
		return "", errors.New("TikTok did not take the file")
	}
	return clip(firstOf(list[0].Video, list[0].Image), 200), nil
}

func (n *tiktok) cover(ctx context.Context, w *work, video string) (string, error) {
	list, _ := json.Marshal([]string{video})
	var info struct {
		List []struct {
			Cover string `json:"video_cover_url"`
		} `json:"list"`
	}
	if err := n.get(ctx, w.s.token, "/file/video/ad/info/", url.Values{"advertiser_id": {w.x.id}, "video_ids": {string(list)}}, &info); err != nil {
		return "", err
	}
	if len(info.List) == 0 || info.List[0].Cover == "" {
		return "", &later{30 * time.Second, "TikTok is preparing the video"}
	}
	var data json.RawMessage
	if err := n.change(ctx, w.s, "/file/image/ad/upload/", map[string]any{"advertiser_id": w.x.id, "upload_type": "UPLOAD_BY_URL", "image_url": info.List[0].Cover, "file_name": "cover-" + w.job.ID[:8] + "-" + clip(video, 60) + ".jpg"}, &data); err != nil {
		return "", err
	}
	return tiktokFile(data)
}

type tiktokThing struct {
	Campaign     text   `json:"campaign_id"`
	CampaignName string `json:"campaign_name"`
	Group        text   `json:"adgroup_id"`
	GroupName    string `json:"adgroup_name"`
	Ad           text   `json:"ad_id"`
	Smart        text   `json:"smart_plus_ad_id"`
	AdName       string `json:"ad_name"`
	Operation    string `json:"operation_status"`
	Secondary    string `json:"secondary_status"`
	Goal         string `json:"optimization_goal"`
	Budget       text   `json:"budget"`
	Mode         string `json:"budget_mode"`
	Made         string `json:"create_time"`
	Text         string `json:"ad_text"`
	Link         string `json:"landing_page_url"`
	Button       string `json:"call_to_action"`
	Video        string `json:"video_id"`
	Texts        []struct {
		Text string `json:"ad_text"`
	} `json:"ad_text_list"`
	Links []struct {
		Link string `json:"landing_page_url"`
	} `json:"landing_page_url_list"`
}

func (t tiktokThing) money() (*int64, string) {
	kind := map[string]string{"BUDGET_MODE_DAY": "daily", "BUDGET_MODE_DYNAMIC_DAILY_BUDGET": "daily", "BUDGET_MODE_TOTAL": "total"}[t.Mode]
	v, err := micros(string(t.Budget), 1_000_000)
	if kind == "" || err != nil || v <= 0 {
		return nil, ""
	}
	return &v, kind
}

func (n *tiktok) list(ctx context.Context, s session, x foundAccount, path string, filter map[string]any) ([]tiktokThing, error) {
	out := []tiktokThing{}
	size := "1000"
	if strings.HasPrefix(path, "/smart_plus/ad/") {
		size = "100"
	}
	for page := 1; page <= maxPages; page++ {
		var b struct {
			List []tiktokThing `json:"list"`
			Page tiktokPage    `json:"page_info"`
		}
		v := url.Values{"advertiser_id": {x.id}, "page": {strconv.Itoa(page)}, "page_size": {size}}
		if len(filter) > 0 {
			v.Set("filtering", string(asJSON(filter)))
		}
		if err := n.get(ctx, s.token, path, v, &b); err != nil {
			return nil, err
		}
		if out = append(out, b.List...); page >= b.Page.Total {
			return out, nil
		}
		if len(out) > maxCampaigns {
			break
		}
	}
	return nil, errTooMuch
}

func (n *tiktok) look(ctx context.Context, w *work) ([]Found, error) {
	d := w.job.Data.Draft
	at := ""
	if tiktokSmart(d.Objective) {
		at = "/smart_plus"
	}
	path, name := "", ""
	filter := map[string]any{}
	switch w.step.Kind {
	case "campaign":
		path, name = "/campaign/get/", d.Name
	case "set":
		path, name = at+"/adgroup/get/", d.Sets[slices.IndexFunc(d.Sets, func(s AdSet) bool { return "set:"+s.ID == w.step.Key })].Name
		filter["campaign_ids"] = []string{firstOf(d.CampaignID, w.made("campaign"))}
	case "ad":
		i := slices.IndexFunc(w.ads, func(x PlannedAd) bool { return adKey(x) == w.step.Key })
		if i < 0 {
			return []Found{}, nil
		}
		path, name = at+"/ad/get/", w.ads[i].Name
		group := w.made("set:" + w.ads[i].Set)
		if group == "" {
			group = d.Sets[slices.IndexFunc(d.Sets, func(s AdSet) bool { return s.ID == w.ads[i].Set })].ExternalID
		}
		filter["adgroup_ids"] = []string{group}
	default:
		return []Found{}, nil
	}
	list, err := n.list(ctx, w.s, w.x, path, filter)
	if err != nil {
		return nil, err
	}
	out := []Found{}
	for _, t := range list {
		id, called := t.Campaign, t.CampaignName
		switch w.step.Kind {
		case "set":
			id, called = t.Group, t.GroupName
		case "ad":
			id, called = text(firstOf(string(t.Smart), string(t.Ad))), t.AdName
		}
		if called != name {
			continue
		}
		f := Found{ID: string(id), Name: called}
		if made, err := time.Parse(time.DateTime, t.Made); err == nil {
			f.At = &made
		}
		out = append(out, f)
	}
	return out, nil
}

// smart is whether an ad group or ad is one of Smart+, which has its own
// addresses.
func (n *tiktok) find(ctx context.Context, s session, x foundAccount, level, id string) (tiktokThing, bool, error) {
	if err := checkID(TikTok, id); err != nil {
		return tiktokThing{}, false, err
	}
	paths := []string{"/campaign/get/"}
	filter := map[string][]string{"/campaign/get/": {"campaign_ids"}, "/adgroup/get/": {"adgroup_ids"}, "/smart_plus/adgroup/get/": {"adgroup_ids"}, "/ad/get/": {"ad_ids"}, "/smart_plus/ad/get/": {"smart_plus_ad_ids"}}
	switch level {
	case "set":
		paths = []string{"/smart_plus/adgroup/get/", "/adgroup/get/"}
	case "ad":
		paths = []string{"/smart_plus/ad/get/", "/ad/get/"}
	}
	var last error
	for _, p := range paths {
		list, err := n.list(ctx, s, x, p, map[string]any{filter[p][0]: []string{id}})
		if err != nil {
			var e *networkError
			if errors.As(err, &e) && !e.signIn && e.wait == 0 && e.status < 500 {
				last = err
				continue
			}
			return tiktokThing{}, false, err
		}
		for _, t := range list {
			if slices.Contains([]text{t.Campaign, t.Group, t.Ad, t.Smart}, text(id)) {
				return t, strings.HasPrefix(p, "/smart_plus"), nil
			}
		}
	}
	if last != nil {
		return tiktokThing{}, false, last
	}
	return tiktokThing{}, false, conflict("TikTok no longer has this")
}

func (n *tiktok) current(ctx context.Context, s session, x foundAccount, level, id string) (live, error) {
	t, _, err := n.find(ctx, s, x, level, id)
	if err != nil {
		return live{}, err
	}
	l := live{id: id, name: map[string]string{"campaign": t.CampaignName, "set": t.GroupName, "ad": t.AdName}[level], state: tiktokState(t.Operation, t.Secondary)}
	if level != "ad" {
		l.budget, l.budgetKind = t.money()
	}
	return l, nil
}

func (n *tiktok) turn(ctx context.Context, s session, x foundAccount, level, id string, on bool) error {
	_, smart, err := n.find(ctx, s, x, level, id)
	if err != nil {
		return err
	}
	body := map[string]any{"advertiser_id": x.id, "operation_status": "DISABLE"}
	if on {
		body["operation_status"] = "ENABLE"
	}
	path := map[string]string{"campaign": "/campaign/status/update/", "set": "/adgroup/status/update/", "ad": "/ad/status/update/"}[level]
	key := map[string]string{"campaign": "campaign_ids", "set": "adgroup_ids", "ad": "ad_ids"}[level]
	if smart {
		if path = "/smart_plus" + path; level == "ad" {
			key = "smart_plus_ad_ids"
		}
	}
	body[key] = []string{id}
	return n.listed(ctx, s, path, body)
}

// listed makes a change whose answer lists what TikTok did not do.
func (n *tiktok) listed(ctx context.Context, s session, path string, body map[string]any) error {
	var b struct {
		Errors []struct {
			Message string `json:"error_message"`
		} `json:"error_list"`
	}
	if err := n.change(ctx, s, path, body, &b); err != nil {
		return err
	}
	if len(b.Errors) > 0 {
		return &networkError{network: TikTok, status: 200, message: clip(firstOf(b.Errors[0].Message, "it was refused"), 300)}
	}
	return nil
}

func (n *tiktok) setBudget(ctx context.Context, s session, x foundAccount, level, id string, amount int64) error {
	_, smart, err := n.find(ctx, s, x, level, id)
	if err != nil {
		return err
	}
	if level == "campaign" {
		return n.change(ctx, s, "/campaign/update/", map[string]any{"advertiser_id": x.id, "campaign_id": id, "budget": decimal(amount)}, nil)
	}
	path := "/adgroup/budget/update/"
	if smart {
		path = "/smart_plus" + path
	}
	return n.listed(ctx, s, path, map[string]any{"advertiser_id": x.id, "budget": []map[string]any{{"adgroup_id": id, "budget": decimal(amount)}}})
}

func (n *tiktok) choices(ctx context.Context, s session, x foundAccount, kind, q, _ string) ([]Choice, error) {
	out := []Choice{}
	q = strings.ToLower(q)
	add := func(id, name, kind, about string) {
		if id != "" && len(out) < 200 && strings.Contains(strings.ToLower(name), q) {
			out = append(out, Choice{ID: clip(id, 80), Name: firstOf(clip(name, 200), id), Kind: clip(kind, 40), About: clip(about, 200)})
		}
	}
	v := url.Values{"advertiser_id": {x.id}}
	switch kind {
	case "pixels":
		for page := 1; page <= 10; page++ {
			var b struct {
				List []struct {
					ID   text   `json:"pixel_id"`
					Code string `json:"pixel_code"`
					Name string `json:"pixel_name"`
				} `json:"pixels"`
				Page tiktokPage `json:"page_info"`
			}
			v.Set("page", strconv.Itoa(page))
			v.Set("page_size", "20")
			if err := n.get(ctx, s.token, "/pixel/list/", v, &b); err != nil {
				return nil, err
			}
			for _, r := range b.List {
				if n := len(out); r.Code != "" {
					if add(string(r.ID), r.Name, "", ""); len(out) > n {
						out[n].Code = clip(r.Code, 40)
					}
				} else {
					add(string(r.ID), r.Name, "", "")
				}
			}
			if page >= b.Page.Total {
				break
			}
		}
	case "identities":
		var last error
		for _, t := range []string{"TT_USER", "BC_AUTH_TT", "AUTH_CODE"} {
			var b struct {
				List []struct {
					ID     string `json:"identity_id"`
					Type   string `json:"identity_type"`
					Name   string `json:"display_name"`
					Center string `json:"identity_authorized_bc_id"`
				} `json:"identity_list"`
			}
			if err := n.get(ctx, s.token, "/identity/get/", url.Values{"advertiser_id": {x.id}, "identity_type": {t}, "page_size": {"100"}}, &b); err != nil {
				last = err
				continue
			}
			for _, r := range b.List {
				add(r.ID, r.Name, firstOf(r.Type, t), r.Center)
			}
		}
		if len(out) == 0 && last != nil {
			return nil, last
		}
	case "audiences":
		var b struct {
			List []struct {
				ID   text   `json:"audience_id"`
				Name string `json:"name"`
				Type string `json:"audience_type"`
			} `json:"list"`
		}
		v.Set("page_size", "100")
		if err := n.get(ctx, s.token, "/dmp/custom_audience/list/", v, &b); err != nil {
			return nil, err
		}
		for _, r := range b.List {
			add(string(r.ID), r.Name, "", r.Type)
		}
	case "places":
		if utf8.RuneCountInString(q) < 2 {
			return out, nil
		}
		var b struct {
			List []struct {
				ID      text   `json:"location_id"`
				Name    string `json:"name"`
				Level   string `json:"level"`
				Country string `json:"region_code"`
			} `json:"region_info"`
		}
		v.Set("placements", `["PLACEMENT_TIKTOK"]`)
		v.Set("objective_type", "TRAFFIC")
		v.Set("level_range", "ALL")
		if err := n.get(ctx, s.token, "/tool/region/", v, &b); err != nil {
			return nil, err
		}
		for _, r := range b.List {
			add(string(r.ID), r.Name, strings.ToLower(r.Level), r.Country)
		}
	case "interests":
		var b struct {
			List []struct {
				ID    text   `json:"interest_category_id"`
				Name  string `json:"interest_category_name"`
				Level int    `json:"level"`
			} `json:"interest_categories"`
		}
		v.Set("version", "2")
		if err := n.get(ctx, s.token, "/tool/interest_category/", v, &b); err != nil {
			return nil, err
		}
		for _, r := range b.List {
			add(string(r.ID), r.Name, "", "")
		}
	case "languages":
		var b struct {
			List []struct {
				Code string `json:"code"`
				Name string `json:"name"`
			} `json:"languages"`
		}
		if err := n.get(ctx, s.token, "/tool/language/", v, &b); err != nil {
			return nil, err
		}
		for _, r := range b.List {
			add(r.Code, r.Name, "", "")
		}
	default:
		return nil, bad("TikTok has no list of %s", clip(kind, 40))
	}
	return out, nil
}

func (n *tiktok) ads(ctx context.Context, s session, x foundAccount) ([]foundSet, []foundAd, error) {
	list, err := n.list(ctx, s, x, "/adgroup/get/", nil)
	if err != nil {
		return nil, nil, err
	}
	sets := []foundSet{}
	for _, t := range list {
		f := foundSet{id: string(t.Group), campaign: string(t.Campaign), name: t.GroupName, state: tiktokState(t.Operation, t.Secondary), networkState: firstOf(t.Secondary, t.Operation), goal: t.Goal}
		f.budget, f.budgetKind = t.money()
		sets = append(sets, f)
	}
	ads := []foundAd{}
	seen := map[text]bool{}
	for _, path := range []string{"/ad/get/", "/smart_plus/ad/get/"} {
		if list, err = n.list(ctx, s, x, path, nil); err != nil {
			var e *networkError
			if path != "/ad/get/" && errors.As(err, &e) && e.wait == 0 && !e.signIn {
				// An account without Smart+ may be refused its list.
				break
			}
			return nil, nil, err
		}
		for _, t := range list {
			id := text(firstOf(string(t.Smart), string(t.Ad)))
			if seen[id] {
				continue
			}
			seen[id] = true
			f := foundAd{id: string(id), campaign: string(t.Campaign), set: string(t.Group), name: t.AdName, state: tiktokState(t.Operation, t.Secondary), networkState: firstOf(t.Secondary, t.Operation),
				body: t.Text, link: t.Link, button: t.Button, media: t.Video}
			if len(t.Texts) > 0 {
				f.body = firstOf(f.body, t.Texts[0].Text)
			}
			if len(t.Links) > 0 {
				f.link = firstOf(f.link, t.Links[0].Link)
			}
			if strings.Contains(t.Secondary, "DENY") {
				f.message = "TikTok did not accept this ad"
			}
			ads = append(ads, f)
		}
	}
	return sets, ads, nil
}

func (n *tiktok) adDays(ctx context.Context, s session, x foundAccount, since, until time.Time) ([]foundAdDay, error) {
	out := []foundAdDay{}
	metrics := `["spend","impressions","reach","clicks","conversion","engagements","total_landing_page_view","video_play_actions","average_video_play","video_watched_2s","video_watched_6s","video_views_p25","video_views_p50","video_views_p75","video_views_p100"]`
	for page := 1; page <= maxPages && len(out) <= maxDays; page++ {
		var b struct {
			List []struct {
				Dimensions struct {
					Ad  text   `json:"ad_id"`
					Day string `json:"stat_time_day"`
				} `json:"dimensions"`
				M map[string]text `json:"metrics"`
			} `json:"list"`
			Page tiktokPage `json:"page_info"`
		}
		if err := n.get(ctx, s.token, "/report/integrated/get/", url.Values{"advertiser_id": {x.id}, "report_type": {"BASIC"}, "data_level": {"AUCTION_AD"}, "dimensions": {`["ad_id","stat_time_day"]`}, "metrics": {metrics},
			"start_date": {day(since)}, "end_date": {day(until)}, "page": {strconv.Itoa(page)}, "page_size": {"1000"}}, &b); err != nil {
			return nil, err
		}
		for _, r := range b.List {
			c := func(k string) int64 { return int64(number(string(r.M[k]))) }
			f := foundAdDay{ad: string(r.Dimensions.Ad), day: clip(r.Dimensions.Day, 10), Figures: Figures{Impressions: c("impressions"), Reach: c("reach"), Clicks: c("clicks"), LinkClicks: c("clicks"), Outbound: c("clicks"),
				Landings: c("total_landing_page_view"), Results: number(string(r.M["conversion"])), Engagement: c("engagements"), Plays3: c("video_watched_2s"), Thru: c("video_watched_6s"),
				P25: c("video_views_p25"), P50: c("video_views_p50"), P75: c("video_views_p75"), P100: c("video_views_p100"), WatchMS: int64(number(string(r.M["average_video_play"])) * 1000 * number(string(r.M["video_play_actions"])))}}
			var err error
			if f.Spend, err = micros(string(r.M["spend"]), 1_000_000); err != nil {
				return nil, err
			}
			out = append(out, f)
		}
		if page >= b.Page.Total {
			return out, nil
		}
	}
	return nil, errTooMuch
}

func (n *tiktok) rankings(ctx context.Context, s session, x foundAccount) (map[string]grade, error) {
	out := map[string]grade{}
	now := n.m.now().UTC()
	for page := 1; page <= maxPages; page++ {
		var b struct {
			List []struct {
				Dimensions struct {
					Ad text `json:"ad_id"`
				} `json:"dimensions"`
				Metrics struct {
					Frequency text `json:"frequency"`
				} `json:"metrics"`
			} `json:"list"`
			Page tiktokPage `json:"page_info"`
		}
		if err := n.get(ctx, s.token, "/report/integrated/get/", url.Values{"advertiser_id": {x.id}, "report_type": {"BASIC"}, "data_level": {"AUCTION_AD"}, "dimensions": {`["ad_id"]`}, "metrics": {`["frequency"]`},
			"start_date": {day(now.AddDate(0, 0, -6))}, "end_date": {day(now)}, "page": {strconv.Itoa(page)}, "page_size": {"1000"}}, &b); err != nil {
			return out, err
		}
		for _, r := range b.List {
			out[string(r.Dimensions.Ad)] = grade{frequency: often(string(r.Metrics.Frequency))}
		}
		if page >= b.Page.Total {
			break
		}
	}
	return out, nil
}
