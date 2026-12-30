package updatebot

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"wemanageit/internal/imageref"
	"wemanageit/internal/netguard"
)

// Notes are what a publisher wrote about the proposed version. The text is
// a stranger's: it is shown as it was written, never rendered.
type Notes struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	Text    string `json:"text"`
	// Cut says there is more at URL.
	Cut bool `json:"cut"`
}

const (
	maxNotes     = 4000
	notesTimeout = 10 * time.Second
	// notesKept is how long an answer, also "none", is used again.
	notesKept = 6 * time.Hour
)

// noteReader reads release notes from the public code hosts it knows. The
// link comes from an image, so no other host is ever asked.
type noteReader struct {
	client *http.Client
	mu     sync.Mutex
	kept   map[string]keptNotes
}

type keptNotes struct {
	notes *Notes
	at    time.Time
}

func newNoteReader() *noteReader {
	return &noteReader{kept: map[string]keptNotes{}, client: &http.Client{
		Timeout:       notesTimeout,
		Transport:     &http.Transport{DialContext: netguard.GuardedDialer(false, notesTimeout).DialContext, ForceAttemptHTTP2: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("it answered with a redirect") },
	}}
}

// releaseAddress is where a code host keeps a repository's release of a
// tag, as an API and as a page.
func releaseAddress(source, tag string) (api, page string) {
	u, err := url.Parse(source)
	if err != nil {
		return "", ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return "", ""
	}
	t := url.PathEscape(tag)
	switch u.Host {
	case "github.com":
		repo := url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1])
		return "https://api.github.com/repos/" + repo + "/releases/tags/" + t, "https://github.com/" + repo + "/releases/tag/" + t
	case "codeberg.org":
		repo := url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1])
		return "https://codeberg.org/api/v1/repos/" + repo + "/releases/tags/" + t, "https://codeberg.org/" + repo + "/releases/tag/" + t
	case "gitlab.com":
		// A project may be in groups of groups; /-/ starts a page in it.
		repo, _, _ := strings.Cut(strings.Join(parts, "/"), "/-/")
		return "https://gitlab.com/api/v4/projects/" + url.PathEscape(repo) + "/releases/" + t, "https://gitlab.com/" + repo + "/-/releases/" + t
	}
	return "", ""
}

// releaseTags are the names a release of an image's tag may have, the
// likeliest first: images often drop the v, and add a variant.
func releaseTags(tag string) []string {
	out := []string{}
	add := func(t string) {
		if t == "" {
			return
		}
		other := "v" + t
		if strings.HasPrefix(t, "v") {
			other = t[1:]
		}
		for _, x := range []string{t, other} {
			seen := false
			for _, o := range out {
				seen = seen || o == x
			}
			if !seen {
				out = append(out, x)
			}
		}
	}
	add(tag)
	if base, _, found := strings.Cut(tag, "-"); found {
		add(base)
	}
	return out
}

// read is a version's release notes, or nil when there are none.
func (n *noteReader) read(ctx context.Context, source, reference string, now time.Time) *Notes {
	_, tag, _ := imageref.Split(reference)
	key := source + " " + tag
	n.mu.Lock()
	k, ok := n.kept[key]
	n.mu.Unlock()
	if ok && now.Sub(k.at) < notesKept {
		return k.notes
	}
	var found *Notes
	for _, t := range releaseTags(tag) {
		api, page := releaseAddress(source, t)
		if api == "" {
			return nil
		}
		text, none, err := n.fetch(ctx, api)
		if err != nil {
			// Not kept: the next proposal asks again.
			return nil
		}
		if none {
			continue
		}
		found = &Notes{Version: t, URL: page}
		found.Text, found.Cut = cutNotes(text)
		if found.Text == "" {
			found = nil
		}
		break
	}
	n.mu.Lock()
	if len(n.kept) > 500 {
		n.kept = map[string]keptNotes{}
	}
	n.kept[key] = keptNotes{found, now}
	n.mu.Unlock()
	return found
}

// fetch reads one release; none says the host has no such release.
func (n *noteReader) fetch(ctx context.Context, address string) (text string, none bool, err error) {
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "WeManageIt")
	res, err := n.client.Do(req)
	if err != nil {
		return "", false, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return "", true, nil
	}
	if res.StatusCode != http.StatusOK {
		return "", false, errors.New(res.Status)
	}
	var release struct {
		// GitHub and Forgejo say body, GitLab description.
		Body        string `json:"body"`
		Description string `json:"description"`
	}
	if err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&release); err != nil {
		return "", false, err
	}
	if release.Body == "" {
		return release.Description, false, nil
	}
	return release.Body, false, nil
}

// cutNotes keeps the readable start of a text.
func cutNotes(s string) (string, bool) {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		// Control and formatting characters could hide or reorder text.
		if r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= maxNotes {
		return s, false
	}
	s = string(r[:maxNotes])
	if i := strings.LastIndexByte(s, '\n'); i > len(s)/2 {
		s = s[:i]
	}
	return strings.TrimSpace(s), true
}

// fenced quotes a text in a Markdown code block it cannot end, so nothing
// in it links, mentions anyone or gives the provider a command.
func fenced(s string) string {
	longest, run := 0, 0
	for _, r := range s {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", max(3, longest+1))
	return fence + "text\n" + s + "\n" + fence + "\n"
}
