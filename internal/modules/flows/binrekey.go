package flows

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/s3"
)

// errBlobDamaged is a stored blob that no key of this Core opens.
var errBlobDamaged = errors.New("the stored file is damaged")

// RekeyBinary moves stored blobs to the master key in charge
// (keyring.Module.Derived): each is encrypted again under a new name, the
// files that use it are pointed to that, and the old bytes are removed. A
// blob that is damaged or gone stays as it is.
func (m *Module) RekeyBinary(ctx context.Context, dry bool) (int, error) {
	if m.Vault == nil || m.DB == nil {
		return 0, nil
	}
	const where = ` FROM flow_binary_blobs WHERE COALESCE(NULLIF(key_id,''),$1)<>$2`
	args := []any{m.Vault.FirstID(), m.Vault.ID()}
	if dry {
		left := 0
		err := m.DB.QueryRow(ctx, `SELECT count(*)`+where, args...).Scan(&left)
		return left, err
	}
	rows, err := m.DB.Query(ctx, `SELECT hash,store,size`+where+` ORDER BY hash`, args...)
	if err != nil {
		return 0, err
	}
	type blob struct {
		Hash, Store string
		Size        int64
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[blob])
	if err != nil {
		return 0, err
	}
	left := 0
	for _, b := range list {
		if ctx.Err() != nil {
			return left, ctx.Err()
		}
		if e := m.rekeyBlob(ctx, b.Hash, b.Store, b.Size); e != nil {
			left, err = left+1, e
		}
	}
	return left, err
}

func (m *Module) rekeyBlob(ctx context.Context, hash, store string, size int64) error {
	be, err := m.backend(ctx, store)
	if err != nil {
		return err
	}
	next, err := m.reencrypt(ctx, be, hash)
	for i := 0; i < 2 && errors.Is(err, errBlobDamaged); i++ {
		// A connection that broke looks the same, and what is given up
		// here cannot be read again.
		time.Sleep(time.Second)
		next, err = m.reencrypt(ctx, be, hash)
	}
	if errors.Is(err, errBlobDamaged) {
		slog.WarnContext(ctx, "Flows: a stored file is damaged or gone and was not moved to the new master key", "blob", hash, "store", store)
		_, err = m.DB.Exec(ctx, `UPDATE flow_binary_blobs SET key_id=$2 WHERE hash=$1`, hash, m.Vault.ID())
		return err
	}
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		// The same content may have been stored anew meanwhile.
		if _, err := tx.Exec(ctx, `INSERT INTO flow_binary_blobs(hash,store,size,key_id) VALUES($1,$2,$3,$4) ON CONFLICT (hash) DO UPDATE SET created_at=now()`, next, store, size, m.Vault.ID()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE flow_binary_files SET blob=$2 WHERE blob=$1`, hash, next); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM flow_binary_blobs WHERE hash=$1`, hash)
		return err
	})
	if err != nil {
		return err
	}
	return be.del(ctx, hash)
}

// reencrypt stores a blob again under the key in charge and returns its new
// name.
func (m *Module) reencrypt(ctx context.Context, be blobBackend, hash string) (string, error) {
	rc, err := be.get(ctx, hash)
	if errors.Is(err, os.ErrNotExist) || s3.NotFound(err) {
		return "", errBlobDamaged
	}
	if err != nil {
		return "", err
	}
	dec, err := newDecReader(rc, m.binaryReadKeys()...)
	if err != nil {
		return "", errBlobDamaged
	}
	defer dec.Close()
	dir := filepath.Join(m.binaryDir(), "tmp")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "k-*")
	if err != nil {
		return "", err
	}
	defer func() { f.Close(); os.Remove(f.Name()) }()
	key, id := m.binaryKeys()
	enc, err := newEncWriter(f, key)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, id)
	if _, err = io.Copy(io.MultiWriter(enc, mac), dec); err != nil {
		if errors.Is(err, errBlobDamaged) {
			return "", errBlobDamaged
		}
		return "", err
	}
	if err = enc.Close(); err != nil {
		return "", err
	}
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return "", err
	}
	next := hex.EncodeToString(mac.Sum(nil))
	return next, be.put(ctx, next, f, size)
}
