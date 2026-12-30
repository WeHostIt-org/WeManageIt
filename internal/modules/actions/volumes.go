package actions

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// VolumeStore keeps named volumes' files in a workspace's storage.
type VolumeStore interface {
	// Pull copies a volume's files into dir and returns a digest of each,
	// by path relative to dir.
	Pull(ctx context.Context, volume, dir string) (map[string]string, error)
	// Push saves the files under dir that are new or changed since before,
	// and removes from the volume those no longer there.
	Push(ctx context.Context, volume, dir string, before map[string]string) (saved, removed int, err error)
	// Copy saves the files under dir into a folder of the storage the same
	// way, and returns their digests for the next copy.
	Copy(ctx context.Context, folder, dir string, before map[string]string) (after map[string]string, saved, removed int, err error)
}

// mountVolumes copies an Action's volumes into its run directory, and
// returns what saves them back afterwards.
func (m *Module) mountVolumes(ctx context.Context, p payload, dir string, out io.Writer) (func() error, error) {
	if len(p.Settings.Volumes) == 0 {
		return func() error { return nil }, nil
	}
	if m.Volumes == nil {
		return nil, errors.New("Volumes need workspace storage, which is not available")
	}
	store, err := m.Volumes(ctx, p.Workspace, p.UserID, p.Job)
	if err != nil {
		return nil, err
	}
	before := map[string]map[string]string{}
	for _, v := range p.Settings.Volumes {
		target := filepath.Join(dir, v.Path)
		if err := os.MkdirAll(target, 0700); err != nil {
			return nil, err
		}
		files, err := store.Pull(ctx, v.Name, target)
		if err != nil {
			return nil, fmt.Errorf("Volume %s could not be restored: %w", v.Name, err)
		}
		before[v.Name] = files
		fmt.Fprintf(out, "Volume %s: %d file(s) in %s/\n", v.Name, len(files), v.Path)
	}
	return func() error {
		for _, v := range p.Settings.Volumes {
			saved, removed, err := store.Push(context.WithoutCancel(ctx), v.Name, filepath.Join(dir, v.Path), before[v.Name])
			if err != nil {
				return fmt.Errorf("Volume %s could not be saved: %w", v.Name, err)
			}
			fmt.Fprintf(out, "Volume %s saved: %d file(s) written, %d removed.\n", v.Name, saved, removed)
		}
		return nil
	}, nil
}
