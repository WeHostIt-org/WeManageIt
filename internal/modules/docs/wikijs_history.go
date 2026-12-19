package docs

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Earlier versions of a Wiki.js page, read through the API when an import
// asks for them (WMI history import). They become the first versions of
// the page the import creates, oldest first, so its History shows how it
// grew; the page's text now is the last version. Pages that already exist
// here never get versions added in front of theirs.

// oldVersion is one earlier version of a page.
type oldVersion struct {
	Title  string `json:"title"`
	Body   string `json:"body"`
	Author string `json:"author,omitempty"`
	Date   string `json:"date,omitempty"`
}

const (
	// maxOldVersions is the most earlier versions a page brings (the
	// newest ones), maxOldVersionBytes the largest text one may have and
	// maxOldVersionsBytes all of a page's earlier versions together.
	maxOldVersions      = 25
	maxOldVersionBytes  = 1 << 20
	maxOldVersionsBytes = 4 << 20
	// maxImportHistoryBytes bounds the earlier versions of all of one
	// import's pages together.
	maxImportHistoryBytes = 256 << 20
)

// apiHistory reads a page's earlier versions, oldest first, with notes on
// what was left out. Versions that look like they hold a secret are left
// out whole, as are versions too large to keep. budget is what is left of
// the import's allowance for earlier versions.
func (a wikiAPI) apiHistory(ctx context.Context, id int, budget int) ([]oldVersion, []string, error) {
	limit := min(maxOldVersionsBytes, budget)
	var trail struct {
		Pages struct {
			History struct {
				Trail []struct {
					VersionID   int    `json:"versionId"`
					VersionDate string `json:"versionDate"`
				} `json:"trail"`
				Total int `json:"total"`
			} `json:"history"`
		} `json:"pages"`
	}
	if err := a.query(ctx, `query($id:Int!,$n:Int!){pages{history(id:$id,offsetPage:0,offsetSize:$n){trail{versionId versionDate} total}}}`,
		map[string]any{"id": id, "n": maxOldVersions}, &trail); err != nil {
		return nil, nil, err
	}
	var notes []string
	h := trail.Pages.History
	if h.Total > maxOldVersions || len(h.Trail) > maxOldVersions {
		notes = append(notes, fmt.Sprintf("Only the newest %d of its %d earlier versions were brought", maxOldVersions, max(h.Total, len(h.Trail))))
	}
	var out []oldVersion
	total, secrets, large := 0, 0, 0
	for i, v := range h.Trail {
		if i == maxOldVersions {
			break
		}
		var res struct {
			Pages struct {
				Version *struct {
					Title       string `json:"title"`
					Content     string `json:"content"`
					Editor      string `json:"editor"`
					AuthorName  string `json:"authorName"`
					VersionDate string `json:"versionDate"`
				} `json:"version"`
			} `json:"pages"`
		}
		if err := a.query(ctx, `query($p:Int!,$v:Int!){pages{version(pageId:$p,versionId:$v){title content editor authorName versionDate}}}`,
			map[string]any{"p": id, "v": v.VersionID}, &res); err != nil {
			return nil, nil, err
		}
		pv := res.Pages.Version
		if pv == nil {
			continue
		}
		// A version too large is left out before any conversion: HTML
		// is allowed twice the size, as converting it shrinks it.
		raw := maxOldVersionBytes
		if pv.Editor == "ckeditor" || pv.Editor == "html" {
			raw *= 2
		}
		if len(pv.Content) > raw {
			large++
			continue
		}
		body := strings.ReplaceAll(pv.Content, "\r\n", "\n")
		if pv.Editor == "ckeditor" || pv.Editor == "html" {
			body, _ = htmlToMarkdown(body)
		}
		if len(body) > maxOldVersionBytes || total+len(body) > limit {
			large++
			continue
		}
		if len(secretFindings(body)) > 0 {
			secrets++
			continue
		}
		total += len(body)
		title := strings.TrimSpace(pv.Title)
		if r := []rune(title); len(r) > 200 {
			title = string(r[:200])
		}
		date := pv.VersionDate
		if date == "" {
			date = v.VersionDate
		}
		out = append(out, oldVersion{Title: title, Body: body, Author: cutBytes(strings.TrimSpace(pv.AuthorName), 120), Date: date})
	}
	if secrets > 0 {
		notes = append(notes, fmt.Sprintf("Left out %s that looked like %s a secret", plural(secrets, "earlier version", "earlier versions"), map[bool]string{true: "it held", false: "they held"}[secrets == 1]))
	}
	if large > 0 {
		notes = append(notes, fmt.Sprintf("Left out %s too large to keep", plural(large, "earlier version", "earlier versions")))
	}
	// Oldest first; versions without a date keep the order the wiki gave.
	slices.Reverse(out)
	slices.SortStableFunc(out, func(x, y oldVersion) int {
		tx, ex := time.Parse(time.RFC3339, x.Date)
		ty, ey := time.Parse(time.RFC3339, y.Date)
		if ex != nil || ey != nil {
			return 0
		}
		return tx.Compare(ty)
	})
	return out, notes, nil
}

// oldVersionTime is when an earlier version was saved in the wiki, or
// now when the wiki did not say.
func oldVersionTime(s string) time.Time {
	if t, err := time.Parse(time.RFC3339, s); err == nil && t.Before(time.Now()) {
		return t
	}
	return time.Now()
}
