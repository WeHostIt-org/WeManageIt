package advertising

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Draft is a campaign before it is published: its goal, budget, ad sets and
// ads. One shape serves the three networks; Search is only for Google and
// Identity only for TikTok.
type Draft struct {
	Kept
	AccountID string `json:"accountId"`
	Name      string `json:"name"`
	// State is draft, publishing, failed or published; JobID is what
	// publishes it.
	State string `json:"state"`
	JobID string `json:"jobId"`
	// CampaignID adds to a campaign that exists at the network.
	CampaignID string `json:"campaignId"`
	Objective  string `json:"objective"`
	// Special are the categories with rules of their own, and the
	// countries they apply in.
	Special          []string `json:"special"`
	SpecialCountries []string `json:"specialCountries"`
	// BudgetAt is campaign, shared by its ad sets, or set.
	BudgetAt string `json:"budgetAt"`
	// Budget is a day's, in millionths.
	Budget    int64  `json:"budget"`
	Bid       string `json:"bid"`
	BidAmount int64  `json:"bidAmount"`
	// Start and End are times in the account's own zone, as
	// 2027-01-02T06:00.
	Start string `json:"start"`
	End   string `json:"end"`
	// Launch starts it at Start by itself, once approved.
	Launch    bool    `json:"launch"`
	Sets      []AdSet `json:"sets"`
	Page      Named   `json:"page"`
	Instagram Named   `json:"instagram"`
	Link      string  `json:"link"`
	Tracking  string  `json:"tracking"`
	Button    string  `json:"button"`
	// NamePattern names the ads: {campaign}, {set}, {picture}, {text}, {n}.
	NamePattern string      `json:"namePattern"`
	Pictures    []AdPicture `json:"pictures"`
	Texts       []AdText    `json:"texts"`
	// Pairs are the ticks: which picture goes with which text.
	Pairs    []Pair     `json:"pairs"`
	Search   SearchPart `json:"search"`
	Identity Identity   `json:"identity"`
}

// Named is something of the network's, with the name it had when chosen.
type Named struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is country, region, city, zip or market for a place.
	Kind string `json:"kind,omitempty"`
	// Radius around a city, with km or mile.
	Radius int    `json:"radius,omitempty"`
	Unit   string `json:"unit,omitempty"`
}

// AdSet is who sees the ads, where, and what counts as a result.
type AdSet struct {
	ID string `json:"id"`
	// ExternalID adds to an ad set that exists.
	ExternalID string  `json:"externalId"`
	Name       string  `json:"name"`
	Goal       string  `json:"goal"`
	Pixel      Named   `json:"pixel"`
	Event      string  `json:"event"`
	Credit     string  `json:"credit"`
	Budget     int64   `json:"budget"`
	Places     []Named `json:"places"`
	LeaveOut   []Named `json:"leaveOut"`
	AgeFrom    int     `json:"ageFrom"`
	AgeTo      int     `json:"ageTo"`
	// Gender is all, women or men.
	Gender    string   `json:"gender"`
	Include   []Named  `json:"include"`
	Exclude   []Named  `json:"exclude"`
	Interests []Named  `json:"interests"`
	Languages []Named  `json:"languages"`
	Devices   []string `json:"devices"`
	// Placements such as facebook:feed; none lets the network choose.
	Placements []string `json:"placements"`
	// Broaden lets the network reach beyond this audience.
	Broaden bool `json:"broaden"`
}

// AdPicture is a picture or video of the library in a draft.
type AdPicture struct {
	ID    string `json:"id"`
	Asset string `json:"asset"`
	// Cover is a picture of the library for a video.
	Cover string `json:"cover"`
	// Sets it goes in; none is every ad set.
	Sets []string `json:"sets"`
	// Why is AI's reason for the split.
	Why string `json:"why,omitempty"`
}

// AdText is what an ad says.
type AdText struct {
	ID          string `json:"id"`
	Headline    string `json:"headline"`
	Text        string `json:"text"`
	Description string `json:"description"`
	Source      string `json:"source"`
}

// Pair is one tick, and its ad's own name if it has one.
type Pair struct {
	Picture string `json:"picture"`
	Text    string `json:"text"`
	Name    string `json:"name"`
}

// SearchPart is what a Google Search campaign needs.
type SearchPart struct {
	Ads       []SearchAd `json:"ads"`
	Keywords  []Keyword  `json:"keywords"`
	Negatives []Keyword  `json:"negatives"`
	// Partners also shows the ads on Google's search partners.
	Partners bool `json:"partners"`
	// Political says that it carries political advertising for the EU.
	Political bool `json:"political"`
}

// SearchAd is one responsive search ad.
type SearchAd struct {
	Headlines    []string `json:"headlines"`
	Descriptions []string `json:"descriptions"`
	Path1        string   `json:"path1"`
	Path2        string   `json:"path2"`
}

// Keyword is a word and how closely a search must match: broad, phrase or
// exact.
type Keyword struct {
	Text  string `json:"text"`
	Match string `json:"match"`
}

// Identity is the TikTok account an ad comes from.
type Identity struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Center is the Business Center that lends it.
	Center string `json:"center"`
	Name   string `json:"name"`
}

func (d *Draft) title() string { return d.Name }

const (
	mostSets  = 20
	mostAds   = 200
	mostTexts = 50
)

var localTime = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d$`)

// check tidies a draft. What is still missing is for ready to say: a draft
// can be saved half done.
func (d *Draft) check(ctx context.Context, m *Module, r *http.Request) error {
	d.Name = line(firstOf(d.Name, "New Campaign"), 200)
	if r != nil {
		a, err := m.account(r, d.AccountID, "buyer")
		if err != nil {
			return err
		}
		if a.Network == Meta && d.Tracking == "" && d.ID == "" {
			s, err := m.settings(ctx)
			if err != nil {
				return err
			}
			d.Tracking = s.trackingFor(a.ID)
		}
	}
	var err error
	if d.Tracking, err = checkTracking(d.Tracking); err != nil {
		return err
	}
	if d.Link = strings.TrimSpace(d.Link); d.Link != "" {
		if err = checkLink(d.Link); err != nil {
			return err
		}
	}
	if len(d.Sets) > mostSets || len(d.Pairs) > mostAds || len(d.Pictures) > mostTexts || len(d.Texts) > mostTexts {
		return bad("A draft holds at most %d ad sets, %d pictures, %d texts and %d ads", mostSets, mostTexts, mostTexts, mostAds)
	}
	if d.Budget < 0 || d.BidAmount < 0 || d.Budget > 1e15 || d.BidAmount > 1e15 {
		return bad("A budget is more than zero")
	}
	for _, t := range []string{d.Start, d.End} {
		if t != "" && !localTime.MatchString(t) {
			return bad("Write a time as 2027-01-02T06:00")
		}
	}
	if d.BudgetAt != "set" {
		d.BudgetAt = "campaign"
	}
	d.Bid, d.Objective, d.Button = firstOf(d.Bid, "lowest"), clip(d.Objective, 60), clip(d.Button, 40)
	d.NamePattern = line(firstOf(d.NamePattern, "{campaign} | {picture} | {text}"), 200)
	d.Special, d.SpecialCountries = lines(d.Special, 10, 60), lines(d.SpecialCountries, 100, 2)
	ids := map[string]bool{}
	fresh := func(id *string) {
		if *id = clip(*id, 40); *id == "" || ids[*id] {
			*id = platform.ID()
		}
		ids[*id] = true
	}
	for i := range d.Sets {
		s := &d.Sets[i]
		fresh(&s.ID)
		s.tidy(i)
		if s.Budget < 0 || s.Budget > 1e15 {
			return bad("A budget is more than zero")
		}
	}
	for i := range d.Pictures {
		p := &d.Pictures[i]
		fresh(&p.ID)
		p.Sets, p.Why = slices.DeleteFunc(p.Sets, func(id string) bool { return !slices.ContainsFunc(d.Sets, func(s AdSet) bool { return s.ID == id }) }), clip(p.Why, 300)
	}
	for i := range d.Texts {
		t := &d.Texts[i]
		fresh(&t.ID)
		t.Headline, t.Text, t.Description, t.Source = line(t.Headline, 255), block(t.Text, 5000), line(t.Description, 255), line(t.Source, 100)
	}
	seen := map[[2]string]bool{}
	d.Pairs = slices.DeleteFunc(d.Pairs, func(p Pair) bool {
		k := [2]string{p.Picture, p.Text}
		gone := seen[k] || !slices.ContainsFunc(d.Pictures, func(x AdPicture) bool { return x.ID == p.Picture }) || !slices.ContainsFunc(d.Texts, func(x AdText) bool { return x.ID == p.Text })
		seen[k] = true
		return gone
	})
	for i := range d.Pairs {
		d.Pairs[i].Name = line(d.Pairs[i].Name, 200)
	}
	d.Search.tidy()
	if d.State == "" {
		d.State = "draft"
	}
	for _, l := range []*[]Pair{&d.Pairs} {
		if *l == nil {
			*l = []Pair{}
		}
	}
	if d.Sets == nil {
		d.Sets = []AdSet{}
	}
	if d.Pictures == nil {
		d.Pictures = []AdPicture{}
	}
	if d.Texts == nil {
		d.Texts = []AdText{}
	}
	return nil
}

func named(l []Named, most int) []Named {
	out := []Named{}
	for _, x := range l {
		x.ID, x.Name, x.Kind = clip(x.ID, 80), clip(x.Name, 200), clip(x.Kind, 20)
		if x.ID != "" && len(out) < most && !slices.ContainsFunc(out, func(o Named) bool { return o.ID == x.ID && o.Kind == x.Kind }) {
			out = append(out, x)
		}
	}
	return out
}

func (s *AdSet) tidy(i int) {
	s.Name = line(firstOf(s.Name, "Ad Set "+strconv.Itoa(i+1)), 200)
	s.Goal, s.Event, s.Credit, s.ExternalID = clip(s.Goal, 60), clip(s.Event, 60), firstOf(clip(s.Credit, 40), "7d_click"), clip(s.ExternalID, 40)
	s.Places, s.LeaveOut, s.Include, s.Exclude = named(s.Places, 250), named(s.LeaveOut, 250), named(s.Include, 50), named(s.Exclude, 50)
	s.Interests, s.Languages, s.Devices, s.Placements = named(s.Interests, 100), named(s.Languages, 50), lines(s.Devices, 5, 40), lines(s.Placements, 40, 60)
	if s.AgeFrom == 0 {
		s.AgeFrom = 18
	}
	if s.AgeTo == 0 {
		s.AgeTo = 65
	}
	if s.Gender != "women" && s.Gender != "men" {
		s.Gender = "all"
	}
}

var matches = []string{"broad", "phrase", "exact"}

func keywords(l []Keyword) []Keyword {
	out := []Keyword{}
	seen := map[Keyword]bool{}
	for _, k := range l {
		k.Text = strings.ToLower(line(k.Text, 80))
		if !slices.Contains(matches, k.Match) {
			k.Match = "broad"
		}
		if k.Text != "" && !seen[k] && len(out) < 1000 {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

func (s *SearchPart) tidy() {
	s.Keywords, s.Negatives = keywords(s.Keywords), keywords(s.Negatives)
	if len(s.Ads) > 3 {
		s.Ads = s.Ads[:3]
	}
	for i := range s.Ads {
		a := &s.Ads[i]
		a.Headlines, a.Descriptions, a.Path1, a.Path2 = lines(a.Headlines, 15, 200), lines(a.Descriptions, 4, 400), line(a.Path1, 50), line(a.Path2, 50)
	}
	if s.Ads == nil {
		s.Ads = []SearchAd{}
	}
}

// PlannedAd is one ad a draft makes.
type PlannedAd struct {
	Set     string `json:"set"`
	Picture string `json:"picture"`
	Text    string `json:"text"`
	Name    string `json:"name"`
}

// ads are the ads a draft makes: each tick, in each ad set its picture goes
// in.
func (d *Draft) ads(names map[string]string) []PlannedAd {
	out := []PlannedAd{}
	taken := map[string]int{}
	for _, s := range d.Sets {
		for _, p := range d.Pairs {
			i := slices.IndexFunc(d.Pictures, func(x AdPicture) bool { return x.ID == p.Picture })
			t := slices.IndexFunc(d.Texts, func(x AdText) bool { return x.ID == p.Text })
			if i < 0 || t < 0 || len(d.Pictures[i].Sets) > 0 && !slices.Contains(d.Pictures[i].Sets, s.ID) {
				continue
			}
			name := p.Name
			if name == "" {
				name = strings.NewReplacer("{campaign}", d.Name, "{set}", s.Name, "{picture}", names[d.Pictures[i].Asset], "{text}", d.Texts[t].Headline, "{n}", strconv.Itoa(len(out)+1)).Replace(d.NamePattern)
			}
			name = line(name, 180)
			// Two ads of one set never share a name, so that the queue can
			// tell which of them a network made.
			k := s.ID + "\n" + strings.ToLower(name)
			if taken[k]++; taken[k] > 1 {
				name += " (" + strconv.Itoa(taken[k]) + ")"
			}
			out = append(out, PlannedAd{Set: s.ID, Picture: p.Picture, Text: p.Text, Name: name})
		}
	}
	return out
}

// daily is the most a draft may spend a day.
func (d *Draft) daily() int64 {
	if d.BudgetAt == "campaign" {
		return d.Budget
	}
	var sum int64
	for _, s := range d.Sets {
		sum += s.Budget
	}
	return sum
}

// at reads a time in an account's own zone. A time the clocks skip or
// repeat is refused, as nobody could say when it starts.
func at(s, zone string) (time.Time, error) {
	loc, err := time.LoadLocation(zone)
	if err != nil {
		loc = time.UTC
	}
	t, err := time.ParseInLocation("2006-01-02T15:04", s, loc)
	if err != nil {
		return t, bad("Write a time as 2027-01-02T06:00")
	}
	if t.Format("2006-01-02T15:04") != s || t.Add(time.Hour).Format("2006-01-02T15:04") == s || t.Add(-time.Hour).Format("2006-01-02T15:04") == s {
		return t, bad("%s is skipped or happens twice when the clocks change. Choose another time", strings.Replace(s, "T", " ", 1))
	}
	return t, nil
}

// Check is one thing looked at before publishing. State is ok, warning or
// error; only an error stops it.
type Check struct {
	State string `json:"state"`
	Title string `json:"title"`
	// Part is the section of the builder that fixes it.
	Part string `json:"part"`
}

// Preflight is what publishing a draft does, and what is wrong with it.
type Preflight struct {
	Checks []Check     `json:"checks"`
	Ready  bool        `json:"ready"`
	Ads    []PlannedAd `json:"ads"`
	// Makes counts what will be made.
	Campaigns int   `json:"campaigns"`
	Sets      int   `json:"sets"`
	Daily     int64 `json:"daily"`
	// Limits cover the account; Left is what the tightest leaves.
	Limits []LimitUse `json:"limits"`
	Left   *int64     `json:"left"`
	// Approval says who must agree before it starts, or is empty.
	Approval string `json:"approval"`
	StartsAt string `json:"startsAt"`
}

func (p *Preflight) add(state, part, title string, args ...any) {
	p.Checks = append(p.Checks, Check{state, fmt.Sprintf(title, args...), part})
	if state == "error" {
		p.Ready = false
	}
}

// preflight checks a draft against the network's rules, the brand's, the
// limits and the landing page.
func (m *Module) preflight(ctx context.Context, a Account, d *Draft) (Preflight, error) {
	p := Preflight{Checks: []Check{}, Ready: true, Limits: []LimitUse{}, Daily: d.daily()}
	assets := map[string]Asset{}
	names := map[string]string{}
	for _, x := range d.Pictures {
		for _, id := range []string{x.Asset, x.Cover} {
			if id == "" || assets[id].ID != "" {
				continue
			}
			as, err := m.asset(ctx, id)
			if err != nil {
				p.add("error", "ads", "A picture is no longer in the library. Choose another")
				continue
			}
			assets[id], names[id] = as, as.Name
		}
	}
	p.Ads = d.ads(names)
	if d.CampaignID == "" {
		p.Campaigns = 1
	}
	for _, s := range d.Sets {
		if s.ExternalID == "" {
			p.Sets++
		}
	}
	if a.Status != "active" {
		p.add("error", "goal", "%s cannot run ads now: %s", a.Name, firstOf(a.StatusNote, "the network limits it"))
	}
	m.networks[a.Network].ready(&p, a, d, assets)
	if d.Start != "" {
		if t, err := at(d.Start, a.Zone); err != nil {
			p.add("error", "budget", "%s", err.Error())
		} else if t.Before(m.now()) {
			p.add("error", "budget", "The start is in the past. Choose a later time, or none")
		} else {
			p.StartsAt = t.UTC().Format(time.RFC3339)
			if e, err := at(d.End, a.Zone); d.End != "" && (err != nil || !e.After(t)) {
				p.add("error", "budget", "The end is not after the start")
			}
		}
	} else if d.Launch {
		p.add("error", "budget", "Choose when it starts by itself")
	} else if d.End != "" {
		if e, err := at(d.End, a.Zone); err != nil || e.Before(m.now()) {
			p.add("error", "budget", "The end is in the past")
		}
	}
	m.checkWords(ctx, &p, d, assets)
	s, err := m.settings(ctx)
	if err != nil {
		return p, err
	}
	if d.Link == "" {
		p.add("error", "page", "Give the page the ads lead to")
	} else if state, note := m.pageUp(ctx, d.Link); state == "ok" {
		p.add("ok", "page", "%s", note)
	} else if s.CheckPages {
		p.add("error", "page", "%s", note)
	} else {
		p.add("warning", "page", "%s", note)
	}
	from := m.now()
	if t, err := at(d.Start, a.Zone); err == nil {
		from = t
	}
	uses, err := m.headroom(ctx, a, p.Daily, from)
	if err != nil {
		status, message := words(err)
		if status == 500 {
			return p, err
		}
		p.add("error", "budget", "%s", message)
	}
	p.Limits = append(p.Limits, uses...)
	for _, u := range uses {
		left := max(0, u.Amount-u.Promised)
		if p.Left == nil || left < *p.Left {
			p.Left = &left
		}
	}
	if m.mustApproveStart(s, p.Daily) {
		p.Approval = "Someone else with publisher access must approve the start"
	}
	return p, nil
}

// checkWords holds texts against the brand of their pictures.
func (m *Module) checkWords(ctx context.Context, p *Preflight, d *Draft, assets map[string]Asset) {
	brands := map[string]bool{}
	for _, a := range assets {
		if a.BrandID != "" {
			brands[a.BrandID] = true
		}
	}
	texts := []string{}
	for _, t := range d.Texts {
		texts = append(texts, t.Headline, t.Text, t.Description)
	}
	for _, a := range d.Search.Ads {
		texts = append(append(texts, a.Headlines...), a.Descriptions...)
	}
	for id := range brands {
		b, err := oneKept[Brand](ctx, m, "brand", id)
		if err != nil {
			continue
		}
		if l := b.neverIn(texts...); len(l) > 0 {
			p.add("warning", "ads", "%s never says %s", b.Name, strings.Join(l, ", "))
		}
	}
}

// pageUp says whether a landing page answers: a monitor in Status knows
// best, else it is opened once.
func (m *Module) pageUp(ctx context.Context, link string) (string, string) {
	u, err := url.Parse(link)
	if err != nil {
		return "error", "The landing page is not a web address"
	}
	if m.Monitor != nil {
		switch m.Monitor(ctx, link) {
		case "up":
			return "ok", "The landing page answers, says its monitor in Status"
		case "down":
			return "error", "The landing page is down, says its monitor in Status"
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	client := m.Pages
	if client == nil {
		client = pageClient
	}
	req, err := http.NewRequestWithContext(ctx, "GET", link, nil)
	if err != nil {
		return "error", "The landing page is not a web address"
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; WeManageIt landing page check)")
	res, err := client.Do(req)
	if err != nil {
		return "error", u.Hostname() + " did not answer"
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 {
		return "error", fmt.Sprintf("The landing page answered %d %s", res.StatusCode, http.StatusText(res.StatusCode))
	}
	return "ok", "The landing page answers"
}

// draftFor is a draft on an account the person may use at a level.
func (m *Module) draftFor(r *http.Request, level string) (Draft, Account, error) {
	d, err := oneKept[Draft](r.Context(), m, "draft", r.PathValue("id"))
	if err != nil {
		return d, Account{}, err
	}
	a, err := m.account(r, d.AccountID, level)
	return d, a, err
}

func (m *Module) listDrafts(_ http.ResponseWriter, r *http.Request) (any, error) {
	list, err := readKept[Draft](r.Context(), m, "draft", "")
	if err != nil {
		return nil, err
	}
	mine, err := m.readable(r)
	if err != nil {
		return nil, err
	}
	list = slices.DeleteFunc(list, func(d Draft) bool {
		return !slices.ContainsFunc(mine, func(a Account) bool { return a.ID == d.AccountID })
	})
	slices.SortFunc(list, func(a, b Draft) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return list, nil
}

func (m *Module) readDraft(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, _, err := m.draftFor(r, "viewer")
	return d, err
}

func (m *Module) saveDraft(w http.ResponseWriter, r *http.Request) (any, error) {
	d, ok := input[Draft](w, r)
	if !ok {
		return raw{}, nil
	}
	id := r.PathValue("id")
	d.State, d.JobID = "draft", ""
	if id == "" {
		d.Kept = Kept{}
	} else {
		old, _, err := m.draftFor(r, "buyer")
		if err != nil {
			return nil, err
		}
		switch old.State {
		case "draft":
		case "failed":
			// Its job goes on with what is changed here.
			if d.AccountID != old.AccountID {
				return nil, conflict("Part of it is already made in this account. Cancel the job in the Publishing Queue to start over")
			}
			d.State, d.JobID = old.State, old.JobID
		default:
			return nil, conflict("This campaign is already published. Change it under Campaigns")
		}
		d.Kept.ID = id
	}
	return &d, saveKept(r.Context(), m, r, "draft", &d)
}

func (m *Module) removeDraft(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, _, err := m.draftFor(r, "buyer")
	if err != nil {
		return nil, err
	}
	if d.State == "publishing" {
		return nil, conflict("It is being published. Cancel that in the Publishing Queue first")
	}
	if _, err = m.DB.Exec(r.Context(), `DELETE FROM advertising_kept WHERE id::text=$1 AND kind='draft'`, d.ID); err == nil {
		m.audited(r, "advertising.draft.delete", d.ID, d, nil)
	}
	return nil, err
}

func (m *Module) checkDraft(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, a, err := m.draftFor(r, "viewer")
	if err != nil {
		return nil, err
	}
	return m.preflight(r.Context(), a, &d)
}

// PublishInput publishes a draft as it was when its checks were read.
type PublishInput struct {
	Revision int `json:"revision"`
}

// publish puts a draft in the queue. Everything is made paused; starting it
// is a change of its own.
func (m *Module) publish(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[PublishInput](w, r)
	if !ok {
		return raw{}, nil
	}
	ctx := r.Context()
	d, a, err := m.draftFor(r, "publisher")
	if err != nil {
		return nil, err
	}
	if d.State != "draft" || d.Revision != in.Revision {
		return nil, changedMeanwhile
	}
	b, err := m.brakes(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	if b.Stopped {
		return nil, conflict("Every ad is paused by %s: %s", b.StoppedBy, b.Why)
	}
	p, err := m.preflight(ctx, a, &d)
	if err != nil {
		return nil, err
	}
	if !p.Ready {
		for _, c := range p.Checks {
			if c.State == "error" {
				return nil, conflict("%s", c.Title)
			}
		}
	}
	u := platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	job := Job{ID: platform.ID(), AccountID: a.ID, Network: a.Network, Kind: "publish", Title: d.Name, DraftID: d.ID, MadeBy: u.Username, UserID: u.ID,
		Steps: m.networks[a.Network].steps(&d, p.Ads), Data: JobData{Draft: &d}}
	job.Note = fmt.Sprintf("Publish paused, %d things", len(job.Steps))
	d.State, d.JobID = "publishing", job.ID
	tag, err := tx.Exec(ctx, `UPDATE advertising_kept SET data=$2,revision=revision+1 WHERE id=$1 AND revision=$3 AND kind='draft'`, d.ID, asJSON(d), d.Revision)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, changedMeanwhile
	}
	if err = m.queue(ctx, tx, &job); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m.audited(r, "advertising.publish", job.ID, nil, map[string]any{"campaign": d.Name, "account": a.Name, "ads": len(p.Ads), "daily": inMoney(p.Daily, a.Currency)})
	if d.Launch {
		start, _ := at(d.Start, a.Zone)
		if _, err = m.change(ctx, u, a, Change{Action: "start", Reason: "Starts on its planned date", After: job.ID, At: &start, Name: d.Name, Amount: p.Daily}); err != nil {
			return nil, err
		}
	}
	m.hurry()
	return m.job(ctx, job.ID)
}

// Preset is a draft's settings without its name, pictures and dates.
type Preset struct {
	Kept
	Name string `json:"name"`
	// Topic groups presets, such as by the business they are for.
	Topic   string `json:"topic"`
	Network string `json:"network"`
	Draft   Draft  `json:"draft"`
}

func (p *Preset) title() string { return p.Name }
func (p *Preset) check(ctx context.Context, m *Module, r *http.Request) error {
	p.Name, p.Topic = line(p.Name, 120), line(p.Topic, 120)
	a, err := m.account(r, p.Draft.AccountID, "buyer")
	if err != nil {
		return err
	}
	p.Network = a.Network
	if err = p.Draft.check(ctx, m, nil); err != nil {
		return err
	}
	d := &p.Draft
	d.Kept, d.Name, d.State, d.JobID, d.CampaignID, d.Start, d.End, d.Launch = Kept{}, "", "", "", "", "", "", false
	d.Pictures, d.Pairs = []AdPicture{}, []Pair{}
	for i := range d.Sets {
		d.Sets[i].ExternalID = ""
	}
	return nil
}
