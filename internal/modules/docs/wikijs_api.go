package docs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"

	"wemanageit/internal/modules/credentials"
)

// Reading Wiki.js through its GraphQL API, with an API key kept in a
// Credential: every request goes through the Credentials service, which
// sends it through Core's outbound guard only to the Credential's allowed
// hosts, as the person who started the import (their use of the
// Credential is checked on every request), and audits the use.

// wikiAPIBase checks the address of a Wiki.js: http or https, a host, no
// credentials, query or fragment.
func wikiAPIBase(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(raw) > 500 {
		return "", errors.New("Give the wiki's address, such as https://wiki.example.com, without a user name, query or fragment")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String(), nil
}

// wikiAPI calls one Wiki.js.
type wikiAPI struct {
	base string
	use  credentials.Use
	svc  credentials.Service
}

// maxAPIAnswer bounds one answer of the API.
const maxAPIAnswer = 32 << 20

func (a wikiAPI) send(ctx context.Context, req *http.Request, limit int64) ([]byte, error) {
	if a.svc == nil {
		return nil, errors.New("Credentials are not available here")
	}
	res, err := a.svc.Do(ctx, a.use, req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, errors.New("The wiki's answer could not be read")
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("The wiki's answer is larger than %d MB", limit>>20)
	}
	if res.StatusCode == 401 || res.StatusCode == 403 {
		return nil, errors.New("The wiki refused the Credential's API key; check it has read access to pages, groups and assets")
	}
	if res.StatusCode >= 300 {
		return nil, fmt.Errorf("The wiki answered %d", res.StatusCode)
	}
	return b, nil
}

// query runs a GraphQL query; out receives its data.
func (a wikiAPI) query(ctx context.Context, q string, vars map[string]any, out any) error {
	body, _ := json.Marshal(map[string]any{"query": q, "variables": vars})
	req, err := http.NewRequestWithContext(ctx, "POST", a.base+"/graphql", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	req.Header.Set("Content-Type", "application/json")
	b, err := a.send(ctx, req, maxAPIAnswer)
	if err != nil {
		return err
	}
	var env struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(b, &env); err != nil {
		return errors.New("The address did not answer as a Wiki.js GraphQL API")
	}
	if len(env.Errors) > 0 {
		return fmt.Errorf("The wiki refused the request: %s", printable(env.Errors[0].Message))
	}
	return json.Unmarshal(env.Data, out)
}

// apiListed is a page as the API's list gives it.
type apiListed struct {
	ID          int      `json:"id"`
	Path        string   `json:"path"`
	Locale      string   `json:"locale"`
	IsPublished bool     `json:"isPublished"`
	IsPrivate   bool     `json:"isPrivate"`
	Tags        []string `json:"tags"`
	// Public is decided from the guests' page rules.
	Public bool `json:"public"`
}

// guestRule is one page rule of the Guests group.
type guestRule struct {
	Deny    bool     `json:"deny"`
	Match   string   `json:"match"`
	Roles   []string `json:"roles"`
	Path    string   `json:"path"`
	Locales []string `json:"locales"`
}

// guestGroup is Wiki.js's Guests group as the import reads it.
type guestGroup struct {
	// Permissions are the group's global permissions: without read:pages
	// there, no page rule lets guests read.
	Permissions []string    `json:"permissions"`
	PageRules   []guestRule `json:"pageRules"`
}

// guestsRead says guests may read a page, conservatively: the group's
// global permissions hold read:pages, an allow of read:pages matches the
// page and no deny does. Anything the import cannot judge the same way as
// Wiki.js (a pattern rule, an unknown match, a group it could not read or
// that has no permissions, as a disabled group has) makes the page
// private.
func guestsRead(g guestGroup, known bool, p apiListed) bool {
	if !known || !p.IsPublished || p.IsPrivate {
		return false
	}
	global := false
	for _, perm := range g.Permissions {
		global = global || perm == "read:pages"
	}
	if !global {
		return false
	}
	rules := g.PageRules
	allow := false
	for _, r := range rules {
		reads := false
		for _, role := range r.Roles {
			reads = reads || role == "read:pages"
		}
		if !reads {
			continue
		}
		if len(r.Locales) > 0 {
			in := false
			for _, l := range r.Locales {
				in = in || l == p.Locale
			}
			if !in {
				continue
			}
		}
		rp := strings.Trim(r.Path, "/")
		matched := false
		switch r.Match {
		case "START":
			matched = rp == "" || p.Path == rp || strings.HasPrefix(p.Path, rp)
		case "EXACT":
			matched = p.Path == rp
		case "END":
			matched = strings.HasSuffix(p.Path, rp)
		case "TAG":
			for _, t := range p.Tags {
				matched = matched || t == r.Path
			}
		default:
			return false
		}
		if matched && r.Deny {
			return false
		}
		allow = allow || matched
	}
	return allow
}

// apiList reads every page's place and the guests' rules.
func (a wikiAPI) apiList(ctx context.Context, locale string) ([]apiListed, []string, error) {
	var lst struct {
		Pages struct {
			List []apiListed `json:"list"`
		} `json:"pages"`
	}
	if err := a.query(ctx, `{pages{list(limit:100000,orderBy:PATH){id path locale isPublished isPrivate tags}}}`, nil, &lst); err != nil {
		return nil, nil, err
	}
	var notes []string
	var rules struct {
		Groups struct {
			Single *guestGroup `json:"single"`
		} `json:"groups"`
	}
	// Group 2 is Wiki.js's Guests group: who may read without signing in.
	known := a.query(ctx, `{groups{single(id:2){permissions pageRules{deny match roles path locales}}}}`, nil, &rules) == nil && rules.Groups.Single != nil
	group := guestGroup{}
	if !known {
		notes = append(notes, "The Guests group's rights could not be read with this key, so every page imports as private")
	} else {
		group = *rules.Groups.Single
		if !slices.Contains(group.Permissions, "read:pages") {
			notes = append(notes, "Guests may not read pages in this wiki (or the group is turned off), so every page imports as private")
		}
	}
	var out []apiListed
	others := 0
	for _, p := range lst.Pages.List {
		if locale != "" && p.Locale != locale {
			others++
			continue
		}
		p.Public = guestsRead(group, known, p)
		out = append(out, p)
	}
	if others > 0 {
		notes = append(notes, fmt.Sprintf("Left %s in other languages, which import separately (one language per import)", plural(others, "page", "pages")))
	}
	if len(out) > defaultImportLimits.Files {
		return nil, nil, fmt.Errorf("The wiki has more than %d pages in this language", defaultImportLimits.Files)
	}
	notes = append(notes, "Wiki.js rights for groups other than Guests are not carried over: pages guests may read import readable by the space's readers, every other page as private")
	return out, notes, nil
}

// apiPage reads one page in full.
func (a wikiAPI) apiPage(ctx context.Context, l apiListed) (sourcePage, error) {
	var res struct {
		Pages struct {
			Single struct {
				Path        string `json:"path"`
				Title       string `json:"title"`
				Description string `json:"description"`
				Content     string `json:"content"`
				Editor      string `json:"editor"`
				IsPublished bool   `json:"isPublished"`
				CreatedAt   string `json:"createdAt"`
				UpdatedAt   string `json:"updatedAt"`
				AuthorName  string `json:"authorName"`
				CreatorName string `json:"creatorName"`
				Tags        []struct {
					Tag string `json:"tag"`
				} `json:"tags"`
			} `json:"single"`
		} `json:"pages"`
	}
	q := `query($id:Int!){pages{single(id:$id){path title description content editor isPublished createdAt updatedAt authorName creatorName tags{tag}}}}`
	if err := a.query(ctx, q, map[string]any{"id": l.ID}, &res); err != nil {
		return sourcePage{}, err
	}
	s := res.Pages.Single
	sp := sourcePage{Path: strings.Trim(l.Path, "/"), Title: strings.TrimSpace(s.Title), Description: s.Description, Format: "markdown",
		Published: s.IsPublished, Created: s.CreatedAt, Updated: s.UpdatedAt, Public: l.Public, Body: strings.ReplaceAll(s.Content, "\r\n", "\n")}
	sp.Author = s.CreatorName
	if s.AuthorName != "" && s.AuthorName != s.CreatorName {
		sp.Author = strings.TrimSpace(s.CreatorName + ", last changed by " + s.AuthorName)
	}
	for _, t := range s.Tags {
		sp.Tags = append(sp.Tags, t.Tag)
	}
	switch s.Editor {
	case "ckeditor", "html":
		sp.Format = "html"
		var notes []string
		sp.Body, notes = htmlToMarkdown(sp.Body)
		sp.Notes = append(sp.Notes, notes...)
	case "markdown", "":
	default:
		sp.Notes = append(sp.Notes, fmt.Sprintf("Written in Wiki.js's %s editor; its text is kept as it was", printable(s.Editor)))
	}
	if sp.Title == "" {
		sp.Title = titleFromPath(sp.Path)
	}
	return sp, nil
}

// apiAsset is an upload the API lists.
type apiAsset struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// apiAssets lists every upload, folder by folder.
func (a wikiAPI) apiAssets(ctx context.Context) ([]apiAsset, error) {
	type folder struct {
		id   int
		path string
	}
	todo := []folder{{0, ""}}
	var out []apiAsset
	for seen := 0; len(todo) > 0; seen++ {
		if seen > 2000 {
			return nil, errors.New("The wiki has more than 2000 upload folders")
		}
		f := todo[0]
		todo = todo[1:]
		var res struct {
			Assets struct {
				Folders []struct {
					ID   int    `json:"id"`
					Slug string `json:"slug"`
				} `json:"folders"`
				List []struct {
					Filename string `json:"filename"`
					FileSize int64  `json:"fileSize"`
				} `json:"list"`
			} `json:"assets"`
		}
		q := `query($f:Int!){assets{folders(parentFolderId:$f){id slug} list(folderId:$f,kind:ALL){filename fileSize}}}`
		if err := a.query(ctx, q, map[string]any{"f": f.id}, &res); err != nil {
			return nil, err
		}
		for _, sub := range res.Assets.Folders {
			if p, ok := cleanSourcePath(path.Join(f.path, sub.Slug)); ok {
				todo = append(todo, folder{sub.ID, p})
			}
		}
		for _, file := range res.Assets.List {
			if p, ok := cleanSourcePath(path.Join(f.path, file.Filename)); ok {
				out = append(out, apiAsset{Path: p, Size: file.FileSize})
			}
		}
		if len(out) > defaultImportLimits.Files {
			return nil, fmt.Errorf("The wiki has more than %d uploads", defaultImportLimits.Files)
		}
	}
	return out, nil
}

// apiDownload reads one upload from its address on the wiki.
func (a wikiAPI) apiDownload(ctx context.Context, p string) ([]byte, error) {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", a.base+"/"+strings.Join(segs, "/"), nil)
	if err != nil {
		return nil, err
	}
	return a.send(ctx, req, defaultImportLimits.File)
}
