package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/objectstore"
	"wemanageit/internal/platform"
)

// Named volumes keep files between runs in the workspace's storage, under
// volumes/<name>/. A run that mounts one gets its files before it starts;
// when it succeeds, new and changed files are written back and files it
// removed are deleted.

// Volume limits, per volume.
const (
	maxVolumeFiles = 10000
	maxVolumeBytes = 1 << 30
)

type volumes struct {
	m         *Module
	store     objectstore.Store
	prefix    string
	workspace string
	user      platform.User
	job       *string
}

// Volumes opens a workspace's storage for a run's volumes. The run's user
// must be allowed to write files: operators and above.
func (m *Module) Volumes(ctx context.Context, workspace, userID, job string) (actions.VolumeStore, error) {
	var u platform.User
	if err := m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, userID).Scan(&u.ID, &u.Username, &u.Role); err != nil {
		return nil, errors.New("The run's account is no longer active")
	}
	if rank(workspaces.Role(ctx, m.DB, workspace, u)) < rank("operator") {
		return nil, errors.New("Volumes need a run by an operator, developer or workspace admin")
	}
	store, c, err := m.open(ctx, workspace, job)
	if err != nil {
		return nil, err
	}
	prefix := "volumes/"
	if c.Prefix != "" {
		prefix = c.Prefix + "/volumes/"
	}
	var j *string
	if job != "" {
		j = &job
	}
	return &volumes{m: m, store: store, prefix: prefix, workspace: workspace, user: u, job: j}, nil
}

func digest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (v *volumes) Pull(ctx context.Context, volume, dir string) (map[string]string, error) {
	base := v.prefix + volume + "/"
	files := map[string]string{}
	page := ""
	var total int64
	for {
		list, next, err := v.store.List(ctx, base, page, 1000)
		if err != nil {
			return nil, err
		}
		for _, o := range list {
			rel := strings.TrimPrefix(o.Key, base)
			if _, err := cleanKey(rel); err != nil {
				return nil, fmt.Errorf("the volume holds an unsafe path %q", rel)
			}
			if total += o.Size; total > maxVolumeBytes || len(files) >= maxVolumeFiles {
				return nil, errors.New("the volume is over 1 GiB or 10,000 files")
			}
			target := filepath.Join(dir, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
				return nil, err
			}
			body, _, err := v.store.Get(ctx, o.Key)
			if err != nil {
				return nil, err
			}
			f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
			if err == nil {
				h := sha256.New()
				_, err = io.Copy(io.MultiWriter(f, h), body)
				f.Close()
				files[rel] = hex.EncodeToString(h.Sum(nil))
			}
			body.Close()
			if err != nil {
				return nil, err
			}
		}
		if next == "" {
			return files, nil
		}
		page = next
	}
}

func (v *volumes) Push(ctx context.Context, volume, dir string, before map[string]string) (saved, removed int, err error) {
	_, saved, removed, err = v.sync(ctx, "volumes/"+volume+"/", dir, before)
	return saved, removed, err
}

func (v *volumes) Copy(ctx context.Context, folder, dir string, before map[string]string) (after map[string]string, saved, removed int, err error) {
	if _, err = cleanKey(folder); err != nil {
		return nil, 0, 0, err
	}
	return v.sync(ctx, folder+"/", dir, before)
}

// sync makes the folder key (as assets are named, without the storage's
// prefix) hold what dir does, given what it held before.
func (v *volumes) sync(ctx context.Context, key, dir string, before map[string]string) (seen map[string]string, saved, removed int, err error) {
	base := strings.TrimSuffix(v.prefix, "volumes/") + key
	seen = map[string]string{}
	var total int64
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		// Only regular files: links could point outside the run.
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if _, err := cleanKey(rel); err != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if total += info.Size(); total > maxVolumeBytes || len(seen) >= maxVolumeFiles {
			return errors.New("the volume would be over 1 GiB or 10,000 files")
		}
		sum, err := digest(path)
		if err != nil {
			return err
		}
		if seen[rel] = sum; before[rel] == sum {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		if err = v.store.Put(ctx, base+rel, f, info.Size(), "application/octet-stream"); err != nil {
			return err
		}
		saved++
		_, _ = v.m.DB.Exec(ctx, `INSERT INTO storage_assets(workspace_id,key,size,content_type,written_by,written_job,written_at) VALUES($1,$2,$3,'application/octet-stream',$4,$5,now())
 ON CONFLICT(workspace_id,key) DO UPDATE SET size=$3,written_by=$4,written_job=$5,written_at=now()`, v.workspace, key+rel, info.Size(), v.user.Username, v.job)
		return nil
	})
	if err != nil {
		return seen, saved, removed, err
	}
	for rel := range before {
		if _, ok := seen[rel]; ok {
			continue
		}
		if err = v.store.Delete(ctx, base+rel); err != nil {
			return seen, saved, removed, err
		}
		removed++
		_, _ = v.m.DB.Exec(ctx, `DELETE FROM storage_assets WHERE workspace_id::text=$1 AND key=$2`, v.workspace, key+rel)
	}
	return seen, saved, removed, nil
}
