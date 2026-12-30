package storage

import (
	"context"
	"errors"
	"io"
	"strings"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/flows"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/objectstore"
	"wemanageit/internal/platform"
)

// Flow runs read and write the workspace's storage with Read File and
// Write File, as the run's user: viewers and above read, operators and
// above write, like uploads.

type flowFiles struct {
	m         *Module
	store     objectstore.Store
	prefix    string
	workspace string
	user      platform.User
	job       *string
}

// Files opens a workspace's storage for a Flow run.
func (m *Module) Files(ctx context.Context, workspace, userID, job string, write bool) (flows.FileStore, error) {
	var u platform.User
	if err := m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, userID).Scan(&u.ID, &u.Username, &u.Role); err != nil {
		return nil, errors.New("the run's account is no longer active")
	}
	role := workspaces.Role(ctx, m.DB, workspace, u)
	if role == "" {
		return nil, errors.New("the run's account is not a member of the workspace")
	}
	if write && rank(role) < rank("operator") {
		return nil, errors.New("Write File needs a run by an operator, developer or workspace admin")
	}
	store, c, err := m.open(ctx, workspace, job)
	if err != nil {
		return nil, err
	}
	var j *string
	if job != "" {
		j = &job
	}
	return &flowFiles{m: m, store: store, prefix: c.Prefix, workspace: workspace, user: u, job: j}, nil
}

func (f *flowFiles) Get(ctx context.Context, key string) (io.ReadCloser, flows.StoredObject, error) {
	key, err := cleanKey(key)
	if err != nil {
		return nil, flows.StoredObject{}, err
	}
	body, o, err := f.store.Get(ctx, full(f.prefix, key))
	if errors.Is(err, objectstore.ErrNotFound) {
		return nil, flows.StoredObject{}, errors.New("no such file in the workspace's storage")
	}
	if err != nil {
		return nil, flows.StoredObject{}, err
	}
	_, _ = f.m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO storage_assets(workspace_id,key,reads,read_job,read_at) VALUES($1,$2,1,$3,now())
 ON CONFLICT(workspace_id,key) DO UPDATE SET reads=storage_assets.reads+1,read_job=$3,read_at=now()`, f.workspace, key, f.job)
	return body, flows.StoredObject{Key: key, Size: o.Size, ContentType: o.ContentType, Modified: o.Modified}, nil
}

func (f *flowFiles) Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) error {
	key, err := cleanKey(key)
	if err != nil {
		return err
	}
	if size > MaxUpload {
		return errors.New("files written to storage are at most 512 MiB")
	}
	if err = f.store.Put(ctx, full(f.prefix, key), body, size, contentType); err != nil {
		return err
	}
	_, _ = f.m.DB.Exec(ctx, `INSERT INTO storage_assets(workspace_id,key,size,content_type,written_by,written_job,written_at) VALUES($1,$2,$3,$4,$5,$6,now())
 ON CONFLICT(workspace_id,key) DO UPDATE SET size=$3,content_type=$4,written_by=$5,written_job=$6,written_at=now()`, f.workspace, key, size, contentType, f.user.Username, f.job)
	return nil
}

func (f *flowFiles) Exists(ctx context.Context, key string) (bool, error) {
	key, err := cleanKey(key)
	if err != nil {
		return false, err
	}
	body, _, err := f.store.Get(ctx, full(f.prefix, key))
	if errors.Is(err, objectstore.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	body.Close()
	return true, nil
}

func (f *flowFiles) List(ctx context.Context, prefix string, limit int) ([]flows.StoredObject, error) {
	if prefix != "" {
		if _, err := cleanKey(strings.TrimSuffix(prefix, "/")); err != nil {
			return nil, err
		}
	}
	base := full(f.prefix, "")
	if f.prefix != "" {
		base = f.prefix + "/"
	}
	var out []flows.StoredObject
	page := ""
	for {
		list, next, err := f.store.List(ctx, base+prefix, page, 1000)
		if err != nil {
			return nil, err
		}
		for _, o := range list {
			out = append(out, flows.StoredObject{Key: strings.TrimPrefix(o.Key, base), Size: o.Size, ContentType: o.ContentType, Modified: o.Modified})
			if len(out) >= limit {
				return out, nil
			}
		}
		if next == "" {
			return out, nil
		}
		page = next
	}
}

// sqlFiles are the same files, as a SQL run uses them.
type sqlFiles struct{ flows.FileStore }

func (f sqlFiles) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	body, o, err := f.FileStore.Get(ctx, key)
	return body, o.Size, err
}

// SQLFiles opens a workspace's storage for a SQL run that keeps its result
// in a file or reads one.
func (m *Module) SQLFiles(ctx context.Context, workspace, userID, job string, write bool) (actions.ObjectFiles, error) {
	if write {
		var u platform.User
		_ = m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, userID).Scan(&u.ID, &u.Username, &u.Role)
		if rank(workspaces.Role(ctx, m.DB, workspace, u)) < rank("operator") {
			return nil, errors.New("Results are written to the workspace's storage only for operators, developers and workspace admins")
		}
	}
	files, err := m.Files(ctx, workspace, userID, job, write)
	if err != nil {
		return nil, err
	}
	return sqlFiles{files}, nil
}
