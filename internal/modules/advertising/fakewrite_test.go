package advertising

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// thing is something made at, or known to, the fake networks.
type item struct {
	network, level, id, name, parent, status string
	budget                                   string
	sent                                     map[string]any
}

// started are the things that exist from the beginning.
func started() []*item {
	return []*item{
		{network: Meta, level: "campaign", id: "11", name: "Spring Sale", status: "ACTIVE", budget: "5000"}, {network: Meta, level: "campaign", id: "12", name: "By Ad Set", status: "PAUSED"},
		{network: Meta, level: "set", id: "1101", name: "Everyone", parent: "11", status: "ACTIVE"}, {network: Meta, level: "ad", id: "1111", name: "Blue Shoes", parent: "1101", status: "ACTIVE"},
		{network: Google, level: "campaign", id: "51", name: "Brand Search", status: "ENABLED", budget: "25000000"},
		{network: Google, level: "set", id: "5101", name: "Brand", parent: "51", status: "ENABLED"}, {network: Google, level: "ad", id: "5111", name: "Search Ad", parent: "5101", status: "ENABLED"},
		{network: TikTok, level: "campaign", id: "71", name: "Launch", status: "ENABLE", budget: "120.5"},
		{network: TikTok, level: "set", id: "7101", name: "Young", parent: "71", status: "ENABLE", budget: "40"}, {network: TikTok, level: "ad", id: "7111", name: "Clip", parent: "7101", status: "ENABLE"},
	}
}

func (f *fakeNetworks) thing(network, id string) *item {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, t := range f.things {
		if t.network == network && t.id == id {
			return t
		}
	}
	return nil
}

func (f *fakeNetworks) of(network, level, parent string) []*item {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []*item{}
	for _, t := range f.things {
		if t.network == network && t.level == level && (parent == "" || t.parent == parent) {
			out = append(out, t)
		}
	}
	return out
}

func (f *fakeNetworks) make(t *item) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.last++
	t.id = strconv.Itoa(900000 + f.last)
	f.things = append(f.things, t)
	return t.id
}

func short(s any) string { v, _ := s.(string); return v }

// more answers what the workspace reads of ads and everything it changes.
func (f *fakeNetworks) more(w http.ResponseWriter, r *http.Request) bool {
	raw, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(strings.NewReader(string(raw)))
	network, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	q := r.URL.Query()
	switch network {
	case Meta:
		if path == "token" || r.Header.Get("Authorization") != "Bearer meta-long" {
			return false
		}
		return f.moreMeta(w, r, path, raw, q)
	case Google:
		if r.Header.Get("developer-token") == "" {
			return false
		}
		return f.moreGoogle(w, path, raw)
	case TikTok:
		if r.Header.Get("Access-Token") != "tiktok-token" {
			return false
		}
		return f.moreTikTok(w, r, path, raw, q)
	}
	return false
}

func (f *fakeNetworks) moreMeta(w http.ResponseWriter, r *http.Request, path string, raw []byte, q url.Values) bool {
	row := func(t *item) obj {
		o := obj{"id": t.id, "name": t.name, "status": t.status, "effective_status": t.status, "account_id": "111", "campaign_id": t.parent, "optimization_goal": "OFFSITE_CONVERSIONS", "created_time": f.now().UTC().Format("2006-01-02T15:04:05-0700")}
		if t.budget != "" {
			o["daily_budget"] = t.budget
		}
		if t.level == "ad" {
			o["adset_id"] = t.parent
			if s := f.thing(Meta, t.parent); s != nil {
				o["campaign_id"] = s.parent
			}
			o["creative"] = obj{"title": "Fast Shoes", "body": "Run.", "image_hash": "hash-" + t.id, "object_story_spec": obj{"link_data": obj{"link": "https://shop.example.com/shoes"}}}
		}
		return o
	}
	rows := func(l []*item) {
		out := []obj{}
		for _, t := range l {
			out = append(out, row(t))
		}
		reply(w, 200, obj{"data": out})
	}
	first, rest, _ := strings.Cut(path, "/")
	if r.Method == "POST" {
		v := map[string]any{}
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
			form, _ := url.ParseQuery(string(raw))
			for k := range form {
				var x any
				if json.Unmarshal([]byte(form.Get(k)), &x) != nil || k == "name" {
					x = form.Get(k)
				}
				v[k] = x
			}
		}
		str := func(k string) string {
			b, _ := json.Marshal(v[k])
			return strings.Trim(string(b), `"`)
		}
		switch rest {
		case "adimages":
			reply(w, 200, obj{"images": obj{"bytes": obj{"hash": "hash" + strconv.Itoa(len(short(v["bytes"])))}}})
		case "advideos":
			body := string(raw)
			switch {
			case strings.Contains(body, "upload_phase=start"):
				reply(w, 200, obj{"video_id": "4001", "upload_session_id": "5", "start_offset": "0", "end_offset": "4"})
			case strings.Contains(body, "transfer"):
				reply(w, 200, obj{"start_offset": "4", "end_offset": "4"})
			default:
				reply(w, 200, obj{"success": true})
			}
		case "campaigns", "adsets", "ads":
			t := &item{network: Meta, level: map[string]string{"campaigns": "campaign", "adsets": "set", "ads": "ad"}[rest], name: short(v["name"]), status: short(v["status"]), sent: v}
			if v["daily_budget"] != nil {
				t.budget = str("daily_budget")
			}
			if rest == "adsets" {
				t.parent = str("campaign_id")
			} else if rest == "ads" {
				t.parent = str("adset_id")
			}
			reply(w, 200, obj{"id": f.make(t)})
		case "":
			t := f.thing(Meta, first)
			if t == nil {
				metaRefusal(w, 803, "Unknown object")
				return true
			}
			f.mu.Lock()
			if v["status"] != nil {
				t.status = short(v["status"])
			}
			if v["daily_budget"] != nil {
				t.budget = str("daily_budget")
			}
			f.mu.Unlock()
			reply(w, 200, obj{"success": true})
		default:
			return false
		}
		return true
	}
	switch {
	case rest == "adsets" && first == "act_111", rest == "ads" && first == "act_111":
		rows(f.of(Meta, map[string]string{"adsets": "set", "ads": "ad"}[rest], ""))
	case rest == "adsets", rest == "ads":
		if strings.HasPrefix(first, "act_") {
			rows(nil)
			return true
		}
		rows(f.of(Meta, map[string]string{"adsets": "set", "ads": "ad"}[rest], first))
	case rest == "campaigns" && first == "act_111" && len(f.of(Meta, "campaign", "")) > 2:
		rows(f.of(Meta, "campaign", ""))
	case rest == "insights" && q.Get("level") == "ad" && q.Get("date_preset") != "":
		reply(w, 200, obj{"data": []obj{{"ad_id": "1111", "quality_ranking": "ABOVE_AVERAGE", "engagement_rate_ranking": "AVERAGE", "conversion_rate_ranking": "UNKNOWN"}}})
	case rest == "insights" && q.Get("level") == "ad":
		var window struct{ Since, Until string }
		_ = json.Unmarshal([]byte(q.Get("time_range")), &window)
		list := []obj{}
		if first == "act_111" {
			eachDay(window.Since, window.Until, func(day string) {
				list = append(list, obj{"ad_id": "1111", "date_start": day, "spend": "10.25", "impressions": "1000", "reach": "800", "clicks": "20", "inline_link_clicks": "15", "outbound_clicks": []obj{{"action_type": "outbound_click", "value": "12"}},
					"actions":       []obj{{"action_type": "video_view", "value": "300"}, {"action_type": "purchase", "value": "2"}, {"action_type": "offsite_conversion.fb_pixel_purchase", "value": "2"}},
					"action_values": []obj{{"action_type": "offsite_conversion.fb_pixel_purchase", "value": "61.5"}}, "results": []obj{{"values": []obj{{"value": "2"}}}}, "video_thruplay_watched_actions": []obj{{"action_type": "video_view", "value": "90"}}})
			})
		}
		reply(w, 200, obj{"data": list})
	case path == "4001":
		reply(w, 200, obj{"status": obj{"video_status": "ready"}})
	case rest == "thumbnails":
		reply(w, 200, obj{"data": []obj{{"uri": "https://cdn.example.com/a.jpg"}, {"uri": "https://cdn.example.com/b.jpg", "is_preferred": true}}})
	case path == "me/accounts":
		reply(w, 200, obj{"data": []obj{{"id": "31", "name": "Shoe Page", "category": "Shoes"}}})
	case rest == "promote_pages":
		reply(w, 200, obj{"data": []obj{{"id": "31", "name": "Shoe Page"}}})
	case rest == "adspixels":
		reply(w, 200, obj{"data": []obj{{"id": "41", "name": "Shop Pixel", "last_fired_time": "2026-12-16T10:00:00+0000"}}})
	case path == "search":
		reply(w, 200, obj{"data": []obj{{"key": "CA", "name": "Canada", "type": "country", "country_name": "Canada"}, {"key": 2421, "name": "Toronto", "type": "city", "region": "Ontario", "country_name": "Canada"}}})
	case rest == "" && f.thing(Meta, first) != nil:
		reply(w, 200, row(f.thing(Meta, first)))
	default:
		return false
	}
	return true
}

func (f *fakeNetworks) moreGoogle(w http.ResponseWriter, path string, raw []byte) bool {
	var body struct {
		Query string           `json:"query"`
		Many  []map[string]any `json:"mutateOperations"`
		Few   []map[string]any `json:"operations"`
	}
	_ = json.Unmarshal(raw, &body)
	sub := func(m any, keys ...string) any {
		for _, k := range keys {
			x, _ := m.(map[string]any)
			m = x[k]
		}
		return m
	}
	switch {
	case strings.HasSuffix(path, "googleAds:mutate"):
		t := &item{network: Google, level: "campaign", sent: map[string]any{"operations": body.Many}}
		answers := []obj{}
		for _, o := range body.Many {
			if c := sub(o, "campaignOperation", "create"); c != nil {
				t.name, t.status = short(sub(c, "name")), short(sub(c, "status"))
			}
			if c := sub(o, "campaignBudgetOperation", "create"); c != nil {
				t.budget = short(sub(c, "amountMicros"))
			}
		}
		id := f.make(t)
		for _, o := range body.Many {
			if o["campaignOperation"] != nil {
				answers = append(answers, obj{"campaignResult": obj{"resourceName": "customers/501/campaigns/" + id}})
			} else {
				answers = append(answers, obj{})
			}
		}
		reply(w, 200, obj{"mutateOperationResponses": answers})
	case strings.HasSuffix(path, ":mutate"):
		for _, o := range body.Few {
			name := short(sub(o, "update", "resourceName"))
			id := name[strings.LastIndexAny(name, "/~")+1:]
			if t := f.thing(Google, id); t != nil {
				f.mu.Lock()
				if s := short(sub(o, "update", "status")); s != "" {
					t.status = s
				}
				if s := short(sub(o, "update", "amountMicros")); s != "" {
					t.budget = s
				}
				f.mu.Unlock()
			}
		}
		reply(w, 200, obj{"results": []obj{}})
	case strings.HasSuffix(path, ":suggest"):
		reply(w, 200, obj{"geoTargetConstantSuggestions": []obj{{"geoTargetConstant": obj{"id": "2124", "name": "Canada", "canonicalName": "Canada", "targetType": "Country"}}}})
	case strings.Contains(body.Query, "segments.date BETWEEN") && strings.Contains(body.Query, "FROM ad_group_ad"):
		parts := strings.Split(body.Query, "'")
		list := []obj{}
		eachDay(parts[1], parts[3], func(day string) {
			list = append(list, obj{"adGroupAd": obj{"ad": obj{"id": "5111"}}, "segments": obj{"date": day}, "metrics": obj{"costMicros": "10000000", "impressions": "500", "clicks": "30", "conversions": 1.5, "conversionsValue": 80.5}})
		})
		reply(w, 200, obj{"results": list})
	case strings.Contains(body.Query, "FROM ad_group_ad"), strings.Contains(body.Query, "FROM ad_group "):
		level := "set"
		if strings.Contains(body.Query, "FROM ad_group_ad") {
			level = "ad"
		}
		list := []obj{}
		for _, t := range f.of(Google, level, "") {
			if i := strings.LastIndex(body.Query, ".id = "); i > 0 && body.Query[i+6:] != t.id {
				continue
			}
			if level == "set" {
				list = append(list, obj{"adGroup": obj{"id": t.id, "name": t.name, "status": t.status, "resourceName": "customers/501/adGroups/" + t.id}, "campaign": obj{"id": t.parent}})
				continue
			}
			list = append(list, obj{"adGroupAd": obj{"status": t.status, "resourceName": "customers/501/adGroupAds/" + t.parent + "~" + t.id, "policySummary": obj{"approvalStatus": "APPROVED"},
				"ad": obj{"id": t.id, "name": t.name, "type": "RESPONSIVE_SEARCH_AD", "finalUrls": []string{"https://shop.example.com/"}, "responsiveSearchAd": obj{"headlines": []obj{{"text": "Shoes"}}, "descriptions": []obj{{"text": "Buy"}}}}},
				"adGroup": obj{"id": t.parent}, "campaign": obj{"id": "51"}})
		}
		reply(w, 200, obj{"results": list})
	case strings.Contains(body.Query, "FROM campaign WHERE campaign."), strings.Contains(body.Query, "FROM campaign") && len(f.of(Google, "campaign", "")) > 1 && !strings.Contains(body.Query, "segments"):
		if strings.Contains(body.Query, "campaign.status != 'REMOVED'") && !strings.Contains(body.Query, "campaign.name = ") && len(f.of(Google, "campaign", "")) == 1 {
			return false
		}
		list := []obj{}
		for _, t := range f.of(Google, "campaign", "") {
			if i := strings.LastIndex(body.Query, "campaign.id = "); i > 0 && body.Query[i+14:] != t.id || strings.Contains(body.Query, "campaign.name = ") && !strings.Contains(body.Query, "'"+t.name+"'") {
				continue
			}
			list = append(list, obj{"campaign": obj{"id": t.id, "name": t.name, "status": t.status, "advertisingChannelType": "SEARCH"}, "campaignBudget": obj{"amountMicros": t.budget, "period": "DAILY", "resourceName": "customers/501/campaignBudgets/" + t.id}})
		}
		reply(w, 200, obj{"results": list})
	default:
		return false
	}
	return true
}

func (f *fakeNetworks) moreTikTok(w http.ResponseWriter, r *http.Request, path string, raw []byte, q url.Values) bool {
	ok := func(data any) { reply(w, 200, obj{"code": 0, "message": "OK", "data": data}) }
	smart := strings.HasPrefix(path, "smart_plus/")
	kind, what, _ := strings.Cut(strings.TrimPrefix(path, "smart_plus/"), "/")
	level := map[string]string{"campaign": "campaign", "adgroup": "set", "ad": "ad"}[kind]
	if r.Method == "POST" {
		var v map[string]any
		_ = json.Unmarshal(raw, &v)
		switch {
		case level != "" && what == "create/":
			t := &item{network: TikTok, level: level, name: firstOf(short(v["campaign_name"]), short(v["adgroup_name"]), short(v["ad_name"])), parent: firstOf(short(v["campaign_id"]), short(v["adgroup_id"])), status: "DISABLE", sent: v}
			if b, err := json.Marshal(v["budget"]); err == nil && v["budget"] != nil {
				t.budget = string(b)
			}
			if l, _ := v["creatives"].([]any); len(l) > 0 {
				t.name = short(l[0].(map[string]any)["ad_name"])
			}
			t.sent["smart"] = smart
			id := f.make(t)
			ok(obj{map[string]string{"campaign": "campaign_id", "set": "adgroup_id", "ad": map[bool]string{true: "smart_plus_ad_id", false: "x"}[smart]}[level]: id, "ad_ids": []string{id}})
		case strings.HasSuffix(what, "status/update/"):
			for _, k := range []string{"campaign_ids", "adgroup_ids", "ad_ids", "smart_plus_ad_ids"} {
				l, _ := v[k].([]any)
				for _, id := range l {
					f.thing(TikTok, short(id)).status = short(v["operation_status"])
				}
			}
			ok(obj{})
		case path == "campaign/update/":
			b, _ := json.Marshal(v["budget"])
			f.thing(TikTok, short(v["campaign_id"])).budget = string(b)
			ok(obj{})
		case path == "file/video/ad/upload/":
			ok([]obj{{"video_id": "v0123"}})
		case path == "file/image/ad/upload/":
			ok(obj{"image_id": "tos/img"})
		default:
			return false
		}
		return true
	}
	switch {
	case level != "" && what == "get/":
		if level == "campaign" && len(f.of(TikTok, "campaign", "")) == 1 && q.Get("filtering") == "" {
			return false
		}
		list := []obj{}
		for _, t := range f.of(TikTok, level, "") {
			made := t.sent != nil && t.sent["smart"] == true
			if level != "campaign" && made != smart || q.Get("filtering") != "" && !strings.Contains(q.Get("filtering"), t.id) && (t.parent == "" || !strings.Contains(q.Get("filtering"), t.parent)) {
				continue
			}
			o := obj{"operation_status": t.status, "budget": t.budget, "budget_mode": "BUDGET_MODE_DAY"}
			switch level {
			case "campaign":
				o["campaign_id"], o["campaign_name"] = t.id, t.name
			case "set":
				o["adgroup_id"], o["adgroup_name"], o["campaign_id"] = t.id, t.name, t.parent
			default:
				o["ad_name"], o["adgroup_id"], o["ad_text"] = t.name, t.parent, "Look"
				if smart {
					o["smart_plus_ad_id"] = t.id
				} else {
					o["ad_id"] = t.id
				}
			}
			list = append(list, o)
		}
		ok(obj{"list": list, "page_info": obj{"page": 1, "total_page": 1}})
	case path == "report/integrated/get/" && q.Get("data_level") == "AUCTION_AD":
		list := []obj{}
		eachDay(q.Get("start_date"), q.Get("end_date"), func(day string) {
			list = append(list, obj{"dimensions": obj{"ad_id": "7111", "stat_time_day": day + " 00:00:00"}, "metrics": obj{"spend": "10.5", "impressions": "900", "clicks": "9", "conversion": "0", "video_watched_2s": "400"}})
		})
		ok(obj{"list": list, "page_info": obj{"page": 1, "total_page": 1}})
	case path == "file/video/ad/info/":
		ok(obj{"list": []obj{{"video_cover_url": "https://cdn.example.com/c.jpg"}}})
	default:
		return false
	}
	return true
}
