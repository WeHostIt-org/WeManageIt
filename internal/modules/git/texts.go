package git

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	textFiles = 3000
	textBytes = 256 << 10
)

// Texts visits the text files of every repository at the head of its
// branch, for Secrets Management's search for values that do not belong
// there. It answers with the names of those it could not read.
func (m *Module) Texts(ctx context.Context, visit func(repository, path, body string)) (skipped []string) {
	skipped = []string{}
	rows, err := m.DB.Query(ctx, `SELECT `+repoColumns+` FROM git_repositories WHERE tenant_id=1 ORDER BY name`)
	if err != nil {
		return skipped
	}
	list := []Repo{}
	for rows.Next() {
		if r, err := scanRepo(rows); err == nil {
			list = append(list, r)
		}
	}
	rows.Close()
	for _, r := range list {
		if m.repositoryTexts(ctx, r, visit) != nil {
			skipped = append(skipped, r.Name)
		}
	}
	return skipped
}

func (m *Module) repositoryTexts(ctx context.Context, r Repo, visit func(repository, path, body string)) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	c, err := m.credential(ctx, r)
	if err != nil {
		return err
	}
	t, err := OpenTree(ctx, r, c, "")
	if err != nil {
		return err
	}
	defer t.Close()
	files, err := t.blobs()
	if err != nil {
		return err
	}
	n := 0
	for path := range files {
		if n++; n > textFiles || ctx.Err() != nil {
			return ErrTooLarge
		}
		b, err := t.ReadBytes(path, textBytes)
		if err != nil || strings.ContainsRune(string(b), 0) || !utf8.Valid(b) {
			continue // Too large to be a configuration file, or no text.
		}
		visit(r.Name, path, string(b))
	}
	return nil
}
