package updatebot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/imageref"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Limits on one scan.
const (
	maxFiles  = 1000
	maxImages = 500
	maxAsked  = 200
	maxFile   = 256 << 10
)

// StackPath is the one file of a saved Stack the bot reads.
const StackPath = "compose.yaml"

// place is a pin with the file it is in.
type place struct {
	path string
	pin  imageref.Pin
}

// contents is what a scan read of a source.
type contents struct {
	places  []place
	skipped []Image
	files   map[string]string
	base    string
	stack   StackFile
	notes   []string
}

func hash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// read collects a source's pins.
func (m *Module) read(ctx context.Context, s Source) (contents, error) {
	c := contents{files: map[string]string{}}
	switch s.Kind {
	case Repository:
		err := m.readRepository(ctx, s, &c)
		return c, err
	case Stack:
		if m.Stack == nil {
			return c, errors.New("This edition has no Compose Stacks")
		}
		f, err := m.Stack(ctx, s.TargetID)
		if err != nil {
			return c, err
		}
		if f.Refusal != "" {
			return c, errors.New(f.Refusal)
		}
		c.stack = f
		err = c.add(s, StackPath, f.Definition)
		return c, err
	case Server:
		err := m.readServer(ctx, s, &c)
		return c, err
	}
	return c, errors.New("Unknown source")
}

func (c *contents) add(s Source, path, content string) error {
	pins, skipped, err := imageref.Find(path, content)
	if err != nil {
		return err
	}
	for _, p := range pins {
		c.places = append(c.places, place{path, p})
	}
	for _, k := range skipped {
		c.skipped = append(c.skipped, Image{SourceID: s.ID, Path: path, Where: k.Where, Line: k.Line, Reference: k.Text, State: Skipped, Message: k.Reason})
	}
	if len(pins)+len(skipped) > 0 {
		c.files[path] = content
	}
	return nil
}

func (m *Module) readRepository(ctx context.Context, s Source, c *contents) error {
	if m.Git == nil {
		return errors.New("This edition has no Git repositories")
	}
	t, err := m.Git.Snapshot(ctx, s.TargetID, s.Branch)
	if err != nil {
		return err
	}
	defer t.Close()
	c.base = t.Commit()
	sizes, err := t.Sizes("")
	if err != nil {
		return err
	}
	names := []string{}
	for name, size := range sizes {
		if imageref.Interesting(name) && included(s, name) {
			if size > maxFile {
				c.notes = append(c.notes, name+" is over 256 KB and was not read")
				continue
			}
			names = append(names, name)
		}
	}
	slices.Sort(names)
	if len(names) > maxFiles {
		c.notes = append(c.notes, fmt.Sprintf("Only the first %d of %d files were read; include fewer paths", maxFiles, len(names)))
		names = names[:maxFiles]
	}
	for _, name := range names {
		b, err := t.ReadBytes(name, maxFile)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			c.notes = append(c.notes, name+" could not be read")
			continue
		}
		if err := c.add(s, name, string(b)); err != nil {
			c.notes = append(c.notes, name+": "+err.Error())
		}
		if len(c.places) > maxImages {
			return fmt.Errorf("The repository names over %d images; include fewer paths", maxImages)
		}
	}
	return nil
}

// readServer reads the containers outside Compose projects: those a
// project made follow their Compose file.
func (m *Module) readServer(ctx context.Context, s Source, c *contents) error {
	list, err := m.Containers(ctx, s.TargetID)
	if err != nil {
		return err
	}
	for _, row := range list {
		labels, _ := row["Labels"].(map[string]any)
		names, _ := row["Names"].([]any)
		if len(names) == 0 || labels["com.docker.compose.project"] != nil || labels["com.docker.swarm.service.id"] != nil {
			continue
		}
		name, _ := names[0].(string)
		name = strings.TrimPrefix(name, "/")
		// A Server shared with tenants runs their containers too.
		if m.Foreign != nil && m.Foreign(texts(labels), name) {
			continue
		}
		image, _ := row["Image"].(string)
		// Kept originals of earlier updates are not running anything.
		if name == "" || strings.HasPrefix(name, "wmi-backup-") || !included(s, name) {
			continue
		}
		if !imageref.Valid(image) {
			c.skipped = append(c.skipped, Image{SourceID: s.ID, Path: name, Where: name, Kind: "container", Reference: strings.ToValidUTF8(image, ""), State: Skipped, Message: "It runs an image by its ID, so there is no version to follow."})
			continue
		}
		c.places = append(c.places, place{name, imageref.Pin{Kind: "container", Where: name, Reference: image}})
	}
	return nil
}

func texts(in map[string]any) map[string]string {
	out := map[string]string{}
	for k, v := range in {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

// asker asks registries, each question once per scan.
type asker struct {
	m       *Module
	env     string
	public  []string
	asked   int
	hosts   map[string]string
	tags    map[string]answer[[]string]
	digests map[string]answer[string]
}

type answer[T any] struct {
	v   T
	err error
}

func (m *Module) asker(env string, public []string) *asker {
	return &asker{m: m, env: env, public: public, hosts: map[string]string{}, tags: map[string]answer[[]string]{}, digests: map[string]answer[string]{}}
}

// allowed says why an image's registry is not asked, or an empty string.
func (a *asker) allowed(ctx context.Context, name string) string {
	host := imageref.Host(name)
	if why, ok := a.hosts[host]; ok {
		return why
	}
	why := ""
	if !slices.Contains(a.public, host) {
		ok, err := a.m.Configured(ctx, a.env, name)
		switch {
		case err != nil:
			why = "The credentials for " + host + " could not be read."
		case !ok:
			why = host + " is not a saved registry. Add it under Registries, or to the public registries in this page's settings."
		}
	}
	a.hosts[host] = why
	return why
}

var errTooMany = fmt.Errorf("only %d images are looked up per scan; split the source", maxAsked)

func (a *asker) listTags(ctx context.Context, name string) ([]string, error) {
	if r, ok := a.tags[name]; ok {
		return r.v, r.err
	}
	if a.asked++; a.asked > maxAsked {
		return nil, errTooMany
	}
	v, err := a.m.Tags(ctx, a.env, name)
	a.tags[name] = answer[[]string]{v, err}
	return v, err
}

func (a *asker) digest(ctx context.Context, name, tag string) (string, error) {
	ref := imageref.Join(name, tag, "")
	if r, ok := a.digests[ref]; ok {
		return r.v, r.err
	}
	if a.asked++; a.asked > 2*maxAsked {
		return "", errTooMany
	}
	v, err := a.m.Digest(ctx, a.env, ref)
	if err == nil && !imageref.ValidDigest(v) {
		v, err = "", errors.New("the registry's digest is not one")
	}
	a.digests[ref] = answer[string]{v, err}
	return v, err
}

// decide says what one pin could become.
func (a *asker) decide(ctx context.Context, s Source, rules []Rule, ignores []Ignore, p place) Image {
	img := Image{SourceID: s.ID, Path: p.path, Where: p.pin.Where, Kind: p.pin.Kind, Line: p.pin.Line, Reference: p.pin.Reference, State: Current}
	set := func(state, message string) Image { img.State, img.Message = state, message; return img }
	name, tag, digest := imageref.Split(p.pin.Reference)
	reach, pin := s.Policy.Reach, s.Policy.Pin
	var allow *regexp.Regexp
	for _, r := range rules {
		if !r.Enabled || (r.SourceID != "" && r.SourceID != s.ID) || !matchImage(r.Image, name) {
			continue
		}
		if r.Reach != "" {
			reach = r.Reach
		}
		if r.Pin != "" {
			pin = r.Pin
		}
		img.group = r.Group
		var err error
		if allow, err = allowPattern(r.Allow); err != nil {
			return set(Failed, err.Error())
		}
		break
	}
	skipTags := []string{}
	for _, i := range ignores {
		if i.Expired || !matchImage(i.Image, name) {
			continue
		}
		if i.Tag == "" {
			return set(Ignored, i.Reason)
		}
		skipTags = append(skipTags, i.Tag)
	}
	if reach == "none" {
		return set(Held, "A rule or the source leaves this image as it is.")
	}
	if tag == "" && digest != "" {
		return set(Skipped, "It names only a digest, so there is no version to follow.")
	}
	if imageref.Floating(tag) && digest == "" && pin != "digest" {
		if tag == "" {
			tag = "latest"
		}
		return set(Skipped, "Its tag "+tag+" moves by itself. Pin a version, or add a rule that pins its digest.")
	}
	if why := a.allowed(ctx, name); why != "" {
		return set(Skipped, why)
	}
	next, change := tag, ""
	if !imageref.Floating(tag) {
		tags, err := a.listTags(ctx, name)
		if err != nil {
			return set(Failed, sentence(err))
		}
		ok := make([]string, 0, len(tags))
		for _, t := range tags {
			if imageref.ValidTag(t) && (allow == nil || allow.MatchString(t)) && !slices.Contains(skipTags, t) {
				ok = append(ok, t)
			}
		}
		if found := imageref.Newer(tag, ok, reach, 3); len(found) > 0 {
			last := found[len(found)-1]
			next, change = last.Tag, last.Change
		}
	}
	to := digest
	if digest != "" || pin == "digest" {
		var err error
		if to, err = a.digest(ctx, name, orLatest(next)); err != nil {
			return set(Failed, sentence(err))
		}
		if change == "" && to != digest {
			change = imageref.Digest
			next = orLatest(next)
		}
	}
	if change == "" {
		return img
	}
	// The digest is what is reviewed and applied, also where the file keeps
	// naming only the tag: a registry can put other content behind one.
	if img.digest = to; to == "" {
		var err error
		if img.digest, err = a.digest(ctx, name, next); err != nil {
			return set(Failed, sentence(err))
		}
	}
	img.State, img.Change, img.Target = Outdated, change, imageref.Join(name, next, to)
	if !imageref.Valid(img.Target) {
		return set(Failed, "The registry's answer is not an image reference.")
	}
	return img
}

func orLatest(tag string) string {
	if tag == "" {
		return "latest"
	}
	return tag
}

// sentence is an error as a short sentence. Errors of the registries and
// git modules never hold credentials.
func sentence(err error) string {
	s := strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' {
			return ' '
		}
		return r
	}, err.Error()))
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300])
	}
	if s == "" {
		return "It failed."
	}
	return strings.ToUpper(s[:1]) + s[1:] + map[bool]string{true: "", false: "."}[strings.HasSuffix(s, ".")]
}

type scanInput struct {
	SourceID      string `json:"sourceId"`
	EnvironmentID string `json:"environmentId,omitempty"`
	ActorID       string `json:"actorId"`
	Propose       bool   `json:"propose"`
}

// queueScan queues a scan of a source as actor.
func (m *Module) queueScan(ctx context.Context, s Source, actor platform.User) (jobs.Job, error) {
	return m.Jobs.Enqueue(ctx, actor, "updatebot.scan", "updatebot:"+s.ID, "Look for image updates in "+s.Name, scanInput{SourceID: s.ID, ActorID: actor.ID, Propose: true})
}

// runScan reads a source, records its images and keeps its proposals.
func (m *Module) runScan(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in scanInput
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid scan")
	}
	s, err := m.source(ctx, in.SourceID)
	if err != nil {
		return errors.New("The source no longer exists")
	}
	waiting, err := m.scan(ctx, s, in.Propose, out)
	message := ""
	if err != nil {
		message = sentence(err)
		m.event(ctx, s.ID, "", "failed", "The scan of "+s.Name+" failed: "+message)
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE updatebot_sources SET last_scan=$2,error=$3,waiting=$4 WHERE id::text=$1`, s.ID, m.now(), message, waiting)
	return err
}

func (m *Module) scan(ctx context.Context, s Source, propose bool, out io.Writer) (int, error) {
	settings, err := m.settings(ctx)
	if err != nil {
		return 0, err
	}
	rules, err := m.rules(ctx)
	if err != nil {
		return 0, err
	}
	ignores, err := m.ignores(ctx)
	if err != nil {
		return 0, err
	}
	// What people decided at the provider counts before anything new.
	if s.Kind == Repository {
		m.refreshSource(ctx, s, true)
	}
	if err = m.owned(ctx, s); err != nil {
		return 0, err
	}
	c, err := m.read(ctx, s)
	if err != nil {
		return 0, err
	}
	for _, n := range c.notes {
		fmt.Fprintln(out, n+".")
	}
	ask := m.asker(s.EnvironmentID, settings.PublicHosts)
	images := c.skipped
	for _, p := range c.places {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		img := ask.decide(ctx, s, rules, ignores, p)
		if m.Vulnerabilities != nil {
			name, _, digest := imageref.Split(img.Reference)
			img.Counts, img.Scanned = m.Vulnerabilities(ctx, name, orReference(digest, img.Reference))
		}
		switch img.State {
		case Outdated:
			fmt.Fprintf(out, "%s: %s in %s can become %s (%s).\n", img.Path, img.Reference, img.Where, img.Target, img.Change)
		case Failed:
			fmt.Fprintf(out, "%s: %s in %s was not checked: %s\n", img.Path, img.Reference, img.Where, img.Message)
		}
		images = append(images, img)
	}
	if err = m.saveImages(ctx, s, images); err != nil {
		return 0, err
	}
	outdated := 0
	for _, i := range images {
		if i.State == Outdated {
			outdated++
		}
	}
	fmt.Fprintf(out, "%d image(s) read, %d with a newer version.\n", len(images), outdated)
	if !propose {
		return 0, nil
	}
	return m.reconcile(ctx, s, c, images, out)
}

// orReference looks an image up by its digest, or by what names it.
func orReference(digest, ref string) string {
	if digest != "" {
		return digest
	}
	return ref
}

func (m *Module) saveImages(ctx context.Context, s Source, images []Image) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	now := m.now()
	for _, i := range images {
		if _, err = tx.Exec(ctx, `INSERT INTO updatebot_images(source_id,path,place,kind,line,reference,state,change,target,message,scanned,counts,since,checked_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,CASE WHEN $7='outdated' THEN $13::timestamptz END,$13)
 ON CONFLICT(source_id,path,place,reference) DO UPDATE SET kind=$4,line=$5,state=$7,change=$8,target=$9,message=$10,scanned=$11,counts=$12,checked_at=$13,
 since=CASE WHEN $7='outdated' THEN COALESCE(updatebot_images.since,$13) END`,
			s.ID, i.Path, i.Where, i.Kind, i.Line, i.Reference, i.State, i.Change, i.Target, i.Message, i.Scanned, jsonOf(i.Counts), now); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `DELETE FROM updatebot_images WHERE source_id::text=$1 AND checked_at<$2`, s.ID, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// wanted is a proposal the images call for.
type wanted struct {
	key     string
	updates []Update
	change  string
	// urgent counts critical findings of the images it replaces.
	urgent int
}

// signature names the versions a proposal is about. The content behind a
// tag is not part of it: saying no to a version is not undone by a rebuild.
func (w wanted) signature() string {
	b := strings.Builder{}
	for _, u := range w.updates {
		fmt.Fprintf(&b, "%s\x00%s\x00%s\x00%s\n", u.Path, u.Where, u.From, u.To)
	}
	return hash(b.String())
}

var rank = map[string]int{"": -1, imageref.Digest: 0, imageref.Patch: 1, imageref.Minor: 2, imageref.Major: 3}

// group sorts outdated images into proposals.
func group(s Source, images []Image) []wanted {
	by := map[string]*wanted{}
	for _, i := range images {
		if i.State != Outdated {
			continue
		}
		name, _, _ := imageref.Split(i.Reference)
		key := "image:" + name
		switch {
		case s.Kind == Server:
			// One container at a time: each is recreated on its own.
			key = "container:" + i.Path
		case i.group != "":
			key = "group:" + i.group
		case s.Policy.Grouping == "file":
			key = "file:" + i.Path
		case s.Policy.Grouping == "source":
			key = "source"
		}
		if s.Policy.SeparateMajor && i.Change == imageref.Major && s.Kind != Server {
			key += ":major"
		}
		w := by[key]
		if w == nil {
			w = &wanted{key: key}
			by[key] = w
		}
		u := Update{Path: i.Path, Where: i.Where, Kind: i.Kind, From: i.Reference, To: i.Target, Change: i.Change, Line: i.Line, Digest: i.digest}
		if !slices.ContainsFunc(w.updates, func(o Update) bool { return o.Path == u.Path && o.Where == u.Where && o.From == u.From }) {
			w.updates = append(w.updates, u)
		}
		if rank[i.Change] > rank[w.change] {
			w.change = i.Change
		}
		w.urgent += i.Counts.Critical
	}
	out := []wanted{}
	for _, w := range by {
		sort.Slice(w.updates, func(a, b int) bool {
			x, y := w.updates[a], w.updates[b]
			return x.Path+"\x00"+x.Where+"\x00"+x.From < y.Path+"\x00"+y.Where+"\x00"+y.From
		})
		out = append(out, *w)
	}
	// The most exposed first, then by name.
	sort.Slice(out, func(a, b int) bool {
		if out[a].urgent != out[b].urgent {
			return out[a].urgent > out[b].urgent
		}
		return out[a].key < out[b].key
	})
	return out
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

// branchFor names a proposal's branch: readable, and unique by its key.
func branchFor(s Source, key string) string {
	slug := key
	if _, rest, ok := strings.Cut(key, ":"); ok {
		slug = rest
	}
	slug = strings.Trim(notSlug.ReplaceAllString(strings.ToLower(slug), "-"), "-")
	if len(slug) > 50 {
		slug = strings.Trim(slug[len(slug)-50:], "-")
	}
	return s.Policy.BranchPrefix + strings.TrimPrefix(slug+"-", "-") + hash(s.ID + key)[:6]
}

// summary names what changes in a few words.
func summary(list []Update) string {
	seen, one := map[string]bool{}, ""
	for _, u := range list {
		name, tag, digest := imageref.Split(u.To)
		_, from, _ := imageref.Split(u.From)
		short := name[strings.LastIndex(name, "/")+1:]
		switch {
		case from != tag && tag != "":
			one = short + " to " + tag
		case digest != "":
			one = short + " " + tag + " to its newest build"
		}
		seen[name] = true
	}
	if len(seen) == 1 {
		return one
	}
	return fmt.Sprintf("%d images", len(seen))
}

func fill(template string, s Source, w wanted, title string) string {
	image, from, to := "", "", ""
	if len(w.updates) > 0 {
		var name string
		name, to, _ = imageref.Split(w.updates[0].To)
		_, from, _ = imageref.Split(w.updates[0].From)
		image = name[strings.LastIndex(name, "/")+1:]
	}
	return strings.NewReplacer("{summary}", summary(w.updates), "{image}", image, "{from}", from, "{to}", to, "{change}", w.change,
		"{count}", fmt.Sprint(len(w.updates)), "{source}", oneLine(s.Name), "{title}", title).Replace(template)
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, s)), " ")
}

// reconcile makes the open proposals say what the images call for, and
// returns how many wait for the window or the limits.
func (m *Module) reconcile(ctx context.Context, s Source, c contents, images []Image, out io.Writer) (int, error) {
	want := group(s, images)
	open, err := m.proposals(ctx, `p.source_id::text=$1 AND p.state IN ('open','applying','watching') AND NOT p.revert`, s.ID)
	if err != nil {
		return 0, err
	}
	// Requests into a branch the source follows no more are closed, and what
	// they proposed is proposed again for the new one.
	open = slices.DeleteFunc(open, func(p Proposal) bool {
		if s.Kind != Repository || p.State != Open || p.Number == 0 || p.request.Target == s.base {
			return false
		}
		m.supersede(ctx, p, "The source follows the branch "+s.base+" now.")
		return true
	})
	// An image whose registry did not answer says nothing about the
	// proposal it is in, so that one stays as it is until the next scan.
	unknown := func(p Proposal) bool {
		return slices.ContainsFunc(images, func(i Image) bool {
			return i.State == Failed && slices.ContainsFunc(p.Updates, func(u Update) bool { return u.Path == i.Path && u.Where == i.Where && u.From == i.Reference })
		})
	}
	byKey := map[string]Proposal{}
	count := 0
	for _, p := range open {
		byKey[p.key] = p
		if p.State == Open {
			count++
		}
	}
	for _, p := range open {
		if p.State == Open && !unknown(p) && !slices.ContainsFunc(want, func(w wanted) bool { return w.key == p.key }) {
			m.supersede(ctx, p, "Its images are up to date, ignored or no longer in the source.")
			fmt.Fprintf(out, "Closed %q: nothing is left of it.\n", p.Title)
			count--
		}
	}
	var today int
	if err = m.DB.QueryRow(ctx, `SELECT count(*) FROM updatebot_proposals WHERE source_id::text=$1 AND created_at>$2 AND NOT revert`, s.ID, m.now().Add(-24*time.Hour)).Scan(&today); err != nil {
		return 0, err
	}
	waiting := 0
	var failed error
	for _, w := range want {
		if ctx.Err() != nil {
			return waiting, ctx.Err()
		}
		p, exists := byKey[w.key]
		if exists {
			if p.State != Open || unknown(p) {
				continue
			}
			stale := s.Kind == Repository && m.stale(s, p, c)
			if p.signature != w.signature() || moved(p.Updates, w.updates) || stale || p.Commit == "" && s.Kind == Repository {
				err = m.rewrite(ctx, s, c, w, p)
				fmt.Fprintf(out, "Updated %q.\n", p.Title)
			}
		} else {
			var last string
			_ = m.DB.QueryRow(ctx, `SELECT state FROM updatebot_proposals WHERE source_id::text=$1 AND key=$2 AND signature=$3 AND NOT revert ORDER BY created_at DESC LIMIT 1`, s.ID, w.key, w.signature()).Scan(&last)
			if slices.Contains([]string{Closed, Broken, RolledBack}, last) {
				fmt.Fprintf(out, "%s was %s before, so it is not proposed again.\n", summary(w.updates), last)
				continue
			}
			if count >= s.Policy.MaxOpen || today >= s.Policy.MaxPerDay || !s.Policy.ProposeWindow.Contains(m.now()) {
				waiting++
				continue
			}
			err = m.propose(ctx, s, c, w, out)
			count++
			today++
		}
		if err != nil {
			fmt.Fprintf(out, "%s: %s\n", summary(w.updates), sentence(err))
			failed = err
		}
		err = nil
	}
	if waiting > 0 {
		fmt.Fprintf(out, "%d proposal(s) wait for the window or the limits.\n", waiting)
	}
	return waiting, failed
}

// moved reports whether a registry serves other content for the versions of
// a proposal than when it was written.
func moved(was, now []Update) bool {
	for _, u := range now {
		if !slices.ContainsFunc(was, func(o Update) bool {
			return o.Path == u.Path && o.Where == u.Where && o.To == u.To && o.Digest == u.Digest
		}) {
			return true
		}
	}
	return false
}

// stale reports a request whose files changed on the base branch since, or
// that the provider says conflicts.
func (m *Module) stale(s Source, p Proposal, c contents) bool {
	if !s.Policy.AutoRebase || p.Edited || p.base == c.base {
		return false
	}
	for path, was := range p.files {
		if hash(c.files[path]) != was {
			return true
		}
	}
	return p.Conflict
}

// edited applies a proposal's updates to the files a scan read.
func edited(c contents, list []Update, back bool) (map[string][]byte, map[string]string, error) {
	edits := map[string][]imageref.Edit{}
	for _, u := range list {
		e := imageref.Edit{Where: u.Where, From: u.From, To: u.To}
		if back {
			e.From, e.To = u.To, u.From
		}
		edits[u.Path] = append(edits[u.Path], e)
	}
	files, hashes := map[string][]byte{}, map[string]string{}
	for path, list := range edits {
		before, ok := c.files[path]
		if !ok {
			return nil, nil, errors.New(path + " is not there any more")
		}
		after, err := imageref.Apply(path, before, list)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", path, err)
		}
		files[path], hashes[path] = []byte(after), hash(before)
	}
	return files, hashes, nil
}

// sourceLink is an image's source address when it is a plain https address
// a person can follow.
func sourceLink(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(raw) > 300 || !linkPattern.MatchString(u.String()) {
		return ""
	}
	return strings.TrimSuffix(strings.TrimSuffix(u.String(), "/"), ".git")
}

var linkPattern = regexp.MustCompile(`^https://[a-z0-9-]+(\.[a-z0-9-]+)+(/[A-Za-z0-9._~/-]*)?$`)
