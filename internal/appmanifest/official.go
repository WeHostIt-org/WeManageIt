package appmanifest

import (
	"embed"
	"fmt"
	"io/fs"
	"sync"
)

// The official catalog ships inside Core, so it works offline and is
// trusted like Core itself. Its manifests were written for this format.
//
//go:embed official/apps/*/app.yaml
var official embed.FS

// Official returns the built-in catalog's apps, in order of their ids.
var Official = sync.OnceValues(func() ([]Loaded, error) {
	files, err := fs.Glob(official, "official/apps/*/app.yaml")
	if err != nil {
		return nil, err
	}
	out := []Loaded{}
	for _, f := range files {
		raw, err := official.ReadFile(f)
		if err != nil {
			return nil, err
		}
		m, err := Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		out = append(out, Loaded{m, raw})
	}
	return out, nil
})

// OfficialFS is the built-in catalog as a directory, for Lint.
func OfficialFS() fs.FS {
	sub, _ := fs.Sub(official, "official")
	return sub
}
