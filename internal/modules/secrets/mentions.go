package secrets

import (
	"context"
	"fmt"
	"strings"
	"time"

	"wemanageit/internal/secretref"
)

// mentionsSchema is migration 14: the files of Git repositories that name
// a secret, as the last search saw them. Reading repositories takes too
// long for the scan of the inventory. A mention is a name or an address,
// never a value.
const mentionsSchema = `
CREATE TABLE secret_mentions(
 repository text NOT NULL, path text NOT NULL, mention text NOT NULL, seen_at timestamptz NOT NULL, PRIMARY KEY(repository,path,mention));
INSERT INTO module_migrations VALUES('secrets',14);`

// maxMentions is how many secrets one file may name.
const maxMentions = 200

// mentions lists what a text names, each the way a document writes it.
func mentions(body string) []string {
	out, seen := []string{}, map[string]bool{}
	add := func(s string) {
		if !seen[s] && len(out) < maxMentions {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, m := range sharedRef.FindAllStringSubmatch(body, -1) {
		add("$var:" + m[1])
	}
	for _, m := range braceRef.FindAllStringSubmatch(body, -1) {
		add("$var:" + m[1])
	}
	for _, m := range resourceRef.FindAllStringSubmatch(body, -1) {
		add("$res:" + strings.TrimRight(m[1], "./-"))
	}
	for _, m := range backendRef.FindAllString(body, -1) {
		if r, err := secretref.Parse(strings.TrimRight(m, ".,;)}")); err == nil {
			add(r.String())
		}
	}
	return out
}

func (m *Module) noteMentions(ctx context.Context, t Text, at time.Time) error {
	list := mentions(t.Body)
	if len(list) == 0 {
		return nil
	}
	_, err := m.DB.Exec(ctx, `INSERT INTO secret_mentions(repository,path,mention,seen_at) SELECT $1,$2,x,$4 FROM unnest($3::text[]) x
 ON CONFLICT(repository,path,mention) DO UPDATE SET seen_at=EXCLUDED.seen_at`, t.Place, t.Detail, list, at)
	return err
}

// mentionUsages are the files that name a secret the inventory has, or one
// in a backend.
func (m *Module) mentionUsages(ctx context.Context, x index) ([]Usage, error) {
	rows, err := m.DB.Query(ctx, `SELECT repository,path,mention FROM secret_mentions ORDER BY 1,2,3`)
	if err != nil {
		return nil, fmt.Errorf("could not read what repositories name: %w", err)
	}
	defer rows.Close()
	out := []Usage{}
	for rows.Next() {
		var repository, path, mention string
		if err = rows.Scan(&repository, &path, &mention); err != nil {
			return nil, err
		}
		hits := x.references("", mention)
		if name, ok := strings.CutPrefix(mention, "$res:"); ok {
			// A file belongs to no workspace: each Credential of that name
			// may be meant.
			for k, id := range x.named {
				if _, n, _ := strings.Cut(k, "/"); n == name {
					hits = append(hits, SourceCredential+":"+id)
				}
			}
		}
		for _, h := range hits {
			out = append(out, Usage{Kind: "git_file", Ref: repository + "/" + path, Name: repository + "/" + path, Detail: "As of the last search", secret: h})
		}
	}
	return out, rows.Err()
}
