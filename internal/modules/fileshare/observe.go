package fileshare

import (
	"context"
	"fmt"
	"io"

	"wemanageit/internal/hostinfo"
)

// ReadFor reads one file of a share (by slug) for another module, as the
// account named username and through its grants, as a transfer job does:
// the grant must allow downloads, at most max bytes are read, and the
// read (or its refusal) is recorded in the share's Activity under session.
// Observe's CSV and SQLite data sources read their file this way.
func (m *Module) ReadFor(ctx context.Context, username, slug, path, session string, max int64) ([]byte, error) {
	var id string
	if err := m.DB.QueryRow(ctx, `SELECT id::text FROM users WHERE username=$1`, username).Scan(&id); err != nil {
		return nil, errNoAccount
	}
	c := Caller{UserID: id, Username: username, Protocol: "job", Session: session}
	a, err := m.AccessTo(ctx, c, slug)
	if err != nil {
		return nil, err
	}
	if a.Unavailable != "" {
		return nil, &hostinfo.Error{Status: 409, Message: a.Unavailable}
	}
	fs, err := m.OpenShare(ctx, a, c)
	if err != nil {
		return nil, err
	}
	f, size, clean, err := fs.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if size > max {
		fs.Refused(ctx, "download", clean, fmt.Sprintf("larger than %d MiB", max>>20))
		return nil, &hostinfo.Error{Status: 413, Message: fmt.Sprintf("The file is larger than %d MiB", max>>20)}
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err == nil && int64(len(b)) > max {
		err = &hostinfo.Error{Status: 413, Message: fmt.Sprintf("The file is larger than %d MiB", max>>20)}
	}
	fs.Record(ctx, "download", clean, int64(len(b)), outcome(err))
	if err != nil {
		return nil, err
	}
	return b, nil
}
