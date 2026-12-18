package iac

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/platform"
)

// A project's README: the README.md (or README) in its folder, read from
// the commit a trusted plan of the project's branch fetched, at most
// maxReadme bytes, kept as text. It shows on the project page and in the
// Docs workspace as an IaC Project live block, read as the reader. A
// commit someone untrusted proposed never replaces it.

const maxReadme = 16 << 10

const readmeKeys = `
ALTER TABLE iac_projects ADD COLUMN IF NOT EXISTS readme text NOT NULL DEFAULT '';
ALTER TABLE iac_projects ADD COLUMN IF NOT EXISTS readme_commit text NOT NULL DEFAULT '';
ALTER TABLE iac_projects ADD COLUMN IF NOT EXISTS readme_at timestamptz;
`

// Readme is a project's README as the newest trusted plan read it.
type Readme struct {
	ProjectID string     `json:"projectId"`
	Project   string     `json:"project"`
	Text      string     `json:"text"`
	Commit    string     `json:"commit"`
	Cut       bool       `json:"cut"`
	ReadAt    *time.Time `json:"readAt"`
}

// readReadme finds the README in a checked source archive.
func readReadme(sourceFile, projectPath string) (string, bool, error) {
	f, err := os.Open(sourceFile)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	dir := "work/"
	if projectPath != "." && projectPath != "" {
		dir = "work/" + strings.Trim(projectPath, "/") + "/"
	}
	tr := tar.NewReader(f)
	best, bestRank := "", 0
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", false, err
		}
		if h.Typeflag != tar.TypeReg || path.Dir(h.Name)+"/" != dir {
			continue
		}
		rank := map[string]int{"readme.md": 3, "readme.markdown": 2, "readme": 1}[strings.ToLower(path.Base(h.Name))]
		if rank <= bestRank {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(tr, maxReadme+1))
		if err != nil {
			return "", false, err
		}
		best, bestRank = string(b), rank
	}
	cut := len(best) > maxReadme
	if cut {
		best = best[:maxReadme]
		for !utf8.ValidString(best) && len(best) > 0 {
			best = best[:len(best)-1]
		}
	}
	return strings.ToValidUTF8(best, ""), cut, nil
}

// keepReadme stores the README a trusted plan of the branch read.
func (m *Module) keepReadme(ctx context.Context, l loaded, sourceFile, commit string) {
	if l.Run.Untrusted || l.Run.MergeRequest != "" || l.Run.Kind == "apply" {
		return
	}
	text, cut, err := readReadme(sourceFile, l.Project.Path)
	if err != nil {
		return
	}
	if cut {
		text += "\n\n[The README is longer than 16 KB; the rest is in the repository.]"
	}
	_, _ = m.DB.Exec(ctx, `UPDATE iac_projects SET readme=$2,readme_commit=$3,readme_at=now() WHERE id=$1`, l.Project.ID, text, commit)
}

// readme reads a project's README (GET /api/iac/projects/{id}/readme).
func (m *Module) readme(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, err := m.project(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Project not found")
		return
	}
	out := Readme{ProjectID: p.ID, Project: p.Name}
	if err = m.DB.QueryRow(r.Context(), `SELECT readme,readme_commit,readme_at FROM iac_projects WHERE id=$1`, p.ID).Scan(&out.Text, &out.Commit, &out.ReadAt); err != nil {
		platform.Error(w, 500, "Could not read the README")
		return
	}
	out.Cut = strings.HasSuffix(out.Text, "the rest is in the repository.]")
	platform.JSON(w, 200, out)
}
