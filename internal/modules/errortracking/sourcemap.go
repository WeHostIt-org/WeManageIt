package errortracking

import (
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"strings"

	"github.com/go-sourcemap/sourcemap"
)

// maxMap is the largest source map, and maxLine the longest line of source
// code shown from one.
const (
	maxMap  = 16 << 20
	maxLine = 300
)

var errMap = errors.New("the file is not a source map (version 3)")

// fileName is how a built file is named in a release: its path, without
// host, query or a leading ~.
func fileName(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		raw = u.Path
	}
	raw, _, _ = strings.Cut(raw, "?")
	raw = strings.TrimPrefix(strings.TrimSpace(raw), "~")
	return clip(path.Clean("/"+raw), 500)
}

// readMap checks a source map and says which build it names itself.
func readMap(b []byte) (id string, err error) {
	var head struct {
		Version int    `json:"version"`
		ID      string `json:"debug_id"`
		ID2     string `json:"debugId"`
	}
	if json.Unmarshal(b, &head) != nil || head.Version != 3 {
		return "", errMap
	}
	if _, err = parseMap(b); err != nil {
		return "", err
	}
	if head.ID == "" {
		head.ID = head.ID2
	}
	return debugID(head.ID), nil
}

// parseMap reads a source map someone uploaded. The library trusts the
// indexes in it, so a broken one may panic, here or in lookup.
func parseMap(b []byte) (c *sourcemap.Consumer, err error) {
	defer func() {
		if recover() != nil {
			c, err = nil, errMap
		}
	}()
	if c, err = sourcemap.Parse("", b); err != nil {
		return nil, errMap
	}
	return c, nil
}

// lookup finds where a place in a built file was written, and changes the
// frame to it.
func lookup(c *sourcemap.Consumer, f *Frame) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	if f.Line < 1 {
		return false
	}
	file, name, at, column, ok := c.Source(f.Line, max(f.Column-1, 0))
	if !ok || file == "" || at < 1 {
		return false
	}
	content := c.SourceContent(file)
	// Bundlers write webpack://name/./src/a.ts and ../src/a.ts.
	own := !strings.Contains(file, "node_modules/")
	if u, err := url.Parse(file); err == nil && u.Scheme != "" {
		file = u.Host + u.Path
	}
	f.File, f.Line, f.Column, f.Mapped, f.InApp, f.Module = clip(strings.TrimPrefix(path.Clean("/"+file), "/"), 500), at, column+1, true, own, ""
	if name != "" {
		f.Function = clip(name, 300)
	}
	f.Before, f.Code, f.After = nil, "", nil
	around(content, f)
	return true
}

// around takes the lines around a frame's from its source.
func around(content string, f *Frame) {
	if content == "" || len(content) > maxMap {
		return
	}
	lines := strings.Split(content, "\n")
	if f.Line > len(lines) {
		return
	}
	i := f.Line - 1
	cut := func(l []string) (out []string) {
		for _, s := range l {
			out = append(out, clip(strings.TrimRight(s, "\r"), maxLine))
		}
		return
	}
	f.Before, f.Code, f.After = cut(lines[max(0, i-5):i]), clip(strings.TrimRight(lines[i], "\r"), maxLine), cut(lines[i+1:min(len(lines), i+6)])
}
