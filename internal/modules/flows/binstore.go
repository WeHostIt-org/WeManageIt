package flows

import (
	"bufio"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"wemanageit/internal/s3"
)

// The binary data store keeps the files items carry in binary. Items hold
// only a reference (BinaryRef); the bytes are stored once per instance
// under a keyed hash of their content, encrypted with AES-256-GCM in 64 KiB
// chunks, on Core's disk or in an S3 Backup Repository.
//
// A file (flow_binary_files) is one named use of some bytes, with a random
// ID; its references (flow_binary_refs) are the runs and Flows that hold
// it. A run's references go when execution retention prunes the run; a
// Flow's (pinned data) while the Flow exists or is in the trash. Once an
// hour sweepBinary removes files nothing refers to, and then bytes no file
// uses, both after 24 hours so nothing a run is writing goes.

const schemaBinary = `
CREATE TABLE IF NOT EXISTS flow_binary_blobs (
 hash text PRIMARY KEY, store text NOT NULL, size bigint NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS flow_binary_files (
 id uuid PRIMARY KEY, blob text NOT NULL, workspace_id uuid NOT NULL, file_name text NOT NULL DEFAULT '', mime_type text NOT NULL DEFAULT '',
 size bigint NOT NULL, created_job uuid, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS flow_binary_files_blob ON flow_binary_files(blob);
CREATE INDEX IF NOT EXISTS flow_binary_files_job ON flow_binary_files(created_job);
CREATE TABLE IF NOT EXISTS flow_binary_refs (
 file_id uuid NOT NULL, job_id uuid REFERENCES flow_runs(job_id) ON DELETE CASCADE, flow_id uuid,
 UNIQUE (file_id, job_id), UNIQUE (file_id, flow_id)
);
ALTER TABLE flow_binary_blobs ADD COLUMN IF NOT EXISTS key_id text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS flow_binary_refs_file ON flow_binary_refs(file_id);
CREATE INDEX IF NOT EXISTS flow_binary_refs_job ON flow_binary_refs(job_id);
`

// Limits. Admins set the largest file and the files one run may write
// within these ranges; the others are fixed.
const (
	defaultMaxFileMiB = 256
	maxMaxFileMiB     = 512
	defaultMaxRunMiB  = 1024
	minMaxRunMiB      = 16
	maxMaxRunMiB      = 8192
	// maxParseBytes is the most a node reads into memory to parse.
	maxParseBytes = 64 << 20
	// binaryGrace is how old unreferenced files and bytes must be before
	// the sweep removes them.
	binaryGrace = 24 * time.Hour
	binChunk    = 64 << 10
)

var (
	binMagic = []byte("WMIB\x01")
	uuidRe   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// errNoBinaryStore is a module without its database (some tests).
var errNoBinaryStore = errors.New("the binary data store is not available")

// ErrBinaryLimit is a file or a run over its size limit.
var ErrBinaryLimit = errors.New("binary limit")

// limitError names the limit a write crossed and where to change it.
type limitError struct{ msg string }

func (e *limitError) Error() string   { return e.msg }
func (e *limitError) Is(t error) bool { return t == ErrBinaryLimit }

// BinarySettings is where binary data goes and how much.
type BinarySettings struct {
	// Store is local (Core's disk, the default) or s3 (a Backup
	// Repository of kind S3, under Prefix).
	Store      string `json:"store"`
	Repository string `json:"repository,omitempty"`
	Prefix     string `json:"prefix,omitempty"`
	MaxFileMiB int    `json:"maxFileMiB,omitempty"`
	MaxRunMiB  int    `json:"maxRunMiB,omitempty"`
}

func (b BinarySettings) maxFile() int64 {
	if b.MaxFileMiB <= 0 {
		return defaultMaxFileMiB << 20
	}
	return int64(b.MaxFileMiB) << 20
}

func (b BinarySettings) maxRun() int64 {
	if b.MaxRunMiB <= 0 {
		return defaultMaxRunMiB << 20
	}
	return int64(b.MaxRunMiB) << 20
}

func (b BinarySettings) prefix() string {
	p := strings.Trim(b.Prefix, "/")
	if p == "" {
		p = "wmi-flow-binary"
	}
	return p
}

var binPrefix = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,200}$`)

func (b *BinarySettings) check() error {
	switch b.Store {
	case "", "local":
		b.Store, b.Repository = "local", ""
	case "s3":
		if !uuidRe.MatchString(b.Repository) {
			return errors.New("Choose an S3 Backup Repository for binary data")
		}
	default:
		return errors.New("Binary data is stored on Core's disk (local) or in an S3 repository (s3)")
	}
	if p := strings.Trim(b.Prefix, "/"); p != "" && (!binPrefix.MatchString(p) || strings.Contains(p, "..") || strings.Contains(p, "//")) {
		return errors.New("Use a prefix of letters, digits, dots, dashes, underscores and slashes")
	}
	b.Prefix = strings.Trim(b.Prefix, "/")
	if b.MaxFileMiB != 0 && (b.MaxFileMiB < 1 || b.MaxFileMiB > maxMaxFileMiB) {
		return errors.New("The largest file is 1–512 MiB")
	}
	if b.MaxRunMiB != 0 && (b.MaxRunMiB < minMaxRunMiB || b.MaxRunMiB > maxMaxRunMiB) {
		return errors.New("A run's files are 16–8192 MiB in all")
	}
	return nil
}

// S3Targets are the S3 Backup Repositories binary data can go to; the
// backup policies module provides them.
type S3Targets interface {
	// BinaryS3Repositories lists the S3 repositories, for Settings.
	BinaryS3Repositories(ctx context.Context) ([]S3Repository, error)
	// BinaryS3Client connects to a repository's bucket, and returns its prefix.
	BinaryS3Client(ctx context.Context, id string) (*s3.Client, string, error)
}

// S3Repository is a Backup Repository of kind S3.
type S3Repository struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Bucket   string `json:"bucket"`
}

// blobBackend holds encrypted blobs by key.
type blobBackend interface {
	put(ctx context.Context, key string, f *os.File, size int64) error
	get(ctx context.Context, key string) (io.ReadCloser, error)
	del(ctx context.Context, key string) error
}

type localBackend struct{ dir string }

func (l localBackend) path(key string) string {
	return filepath.Join(l.dir, key[:2], key[2:4], key)
}

func (l localBackend) put(_ context.Context, key string, f *os.File, _ int64) error {
	p := l.path(key)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	f.Close()
	return os.Rename(f.Name(), p)
}

func (l localBackend) get(_ context.Context, key string) (io.ReadCloser, error) {
	return os.Open(l.path(key))
}

func (l localBackend) del(_ context.Context, key string) error {
	err := os.Remove(l.path(key))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

type s3Backend struct {
	c      *s3.Client
	prefix string
}

func (b s3Backend) key(key string) string { return b.prefix + "/" + key[:2] + "/" + key }

func (b s3Backend) put(ctx context.Context, key string, f *os.File, size int64) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return b.c.Put(ctx, b.key(key), f, size, "application/octet-stream")
}

func (b s3Backend) get(ctx context.Context, key string) (io.ReadCloser, error) {
	return b.c.Get(ctx, b.key(key))
}

func (b s3Backend) del(ctx context.Context, key string) error {
	err := b.c.Delete(ctx, b.key(key))
	if s3.NotFound(err) {
		return nil
	}
	return err
}

// binaryDir is where the local store and temporary files live.
func (m *Module) binaryDir() string {
	if m.BinaryDir != "" {
		return m.BinaryDir
	}
	return filepath.Join("data", "flow-binary")
}

// storeName is the store new blobs go to, as flow_binary_blobs.store
// records it: local, or s3:<repository>/<prefix>.
func storeName(b BinarySettings) string {
	if b.Store == "s3" {
		return "s3:" + b.Repository + "/" + b.prefix()
	}
	return "local"
}

// backend opens a store by its recorded name.
func (m *Module) backend(ctx context.Context, name string) (blobBackend, error) {
	if m.testBackend != nil {
		return m.testBackend, nil
	}
	if name == "local" {
		return localBackend{dir: m.binaryDir()}, nil
	}
	rest, ok := strings.CutPrefix(name, "s3:")
	repo, prefix, _ := strings.Cut(rest, "/")
	if !ok || m.S3 == nil {
		return nil, errors.New("the binary data store's S3 repository is not available")
	}
	c, base, err := m.S3.BinaryS3Client(ctx, repo)
	if err != nil {
		return nil, fmt.Errorf("the binary data store's S3 repository cannot be used: %w", err)
	}
	if base = strings.Trim(base, "/"); base != "" {
		prefix = base + "/" + prefix
	}
	return s3Backend{c: c, prefix: prefix}, nil
}

// binaryKeys are the keys that encrypt blobs and name them. Reading also
// takes the other key of a replacement of the master key (binaryReadKeys).
func (m *Module) binaryKeys() (enc, id []byte) {
	if m.Vault == nil {
		k := sha256.Sum256([]byte("wemanageit test binary key"))
		return k[:], k[:]
	}
	return m.Vault.Derive(binDataPurpose), m.Vault.Derive("flow-binary-id")
}

const binDataPurpose = "flow-binary-data"

func (m *Module) binaryReadKeys() [][]byte {
	if m.Vault == nil {
		k, _ := m.binaryKeys()
		return [][]byte{k}
	}
	return m.Vault.DeriveAccepted(binDataPurpose)
}

// binaryKeyID names the master key of the blobs written now.
func (m *Module) binaryKeyID() string {
	if m.Vault == nil {
		return ""
	}
	return m.Vault.ID()
}

// encWriter encrypts a stream in chunks: magic, an 8-byte nonce prefix,
// then sealed chunks whose nonces count up and whose additional data marks
// the last one, so a truncated or reordered blob fails to open.
type encWriter struct {
	w     io.Writer
	aead  cipher.AEAD
	base  [8]byte
	n     uint32
	buf   []byte
	plain int64
}

func newEncWriter(w io.Writer, key []byte) (*encWriter, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	e := &encWriter{w: w, aead: aead, buf: make([]byte, 0, binChunk)}
	if _, err = rand.Read(e.base[:]); err != nil {
		return nil, err
	}
	if _, err = w.Write(binMagic); err != nil {
		return nil, err
	}
	_, err = w.Write(e.base[:])
	return e, err
}

func (e *encWriter) seal(last bool) error {
	nonce := make([]byte, 12)
	copy(nonce, e.base[:])
	binary.BigEndian.PutUint32(nonce[8:], e.n)
	e.n++
	ad := []byte{0}
	if last {
		ad[0] = 1
	}
	_, err := e.w.Write(e.aead.Seal(nil, nonce, e.buf, ad))
	e.buf = e.buf[:0]
	return err
}

func (e *encWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		if len(e.buf) == binChunk {
			if err := e.seal(false); err != nil {
				return 0, err
			}
		}
		k := min(binChunk-len(e.buf), len(p))
		e.buf = append(e.buf, p[:k]...)
		p = p[k:]
	}
	e.plain += int64(n)
	return n, nil
}

func (e *encWriter) Close() error { return e.seal(true) }

// decReader opens what encWriter wrote.
type decReader struct {
	r *bufio.Reader
	c io.Closer
	// aead is the key that opened the first chunk, one of keys.
	aead cipher.AEAD
	keys []cipher.AEAD
	base []byte
	n    uint32
	out  []byte
	done bool
}

func newDecReader(rc io.ReadCloser, keys ...[]byte) (*decReader, error) {
	d := &decReader{c: rc}
	for _, key := range keys {
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		d.keys = append(d.keys, aead)
	}
	d.aead = d.keys[0]
	d.r = bufio.NewReaderSize(rc, binChunk+d.aead.Overhead()+1)
	head := make([]byte, len(binMagic)+8)
	if _, err := io.ReadFull(d.r, head); err != nil || string(head[:len(binMagic)]) != string(binMagic) {
		rc.Close()
		return nil, errBlobDamaged
	}
	d.base = head[len(binMagic):]
	return d, nil
}

func (d *decReader) Read(p []byte) (int, error) {
	for len(d.out) == 0 {
		if d.done {
			return 0, io.EOF
		}
		sealed := make([]byte, binChunk+d.aead.Overhead())
		n, err := io.ReadFull(d.r, sealed)
		last := false
		switch {
		case err == io.ErrUnexpectedEOF:
			last = true
		case err != nil && err != io.EOF:
			return 0, err
		case err != nil:
			return 0, errBlobDamaged
		default:
			if _, perr := d.r.Peek(1); perr == io.EOF {
				last = true
			}
		}
		nonce := make([]byte, 12)
		copy(nonce, d.base)
		binary.BigEndian.PutUint32(nonce[8:], d.n)
		d.n++
		ad := []byte{0}
		if last {
			ad[0] = 1
		}
		plain, oerr := d.aead.Open(nil, nonce, sealed[:n], ad)
		for i := 1; oerr != nil && d.n == 1 && i < len(d.keys); i++ {
			d.aead = d.keys[i]
			plain, oerr = d.aead.Open(nil, nonce, sealed[:n], ad)
		}
		if oerr != nil {
			return 0, errBlobDamaged
		}
		d.out, d.done = plain, last
	}
	n := copy(p, d.out)
	d.out = d.out[n:]
	return n, nil
}

func (d *decReader) Close() error { return d.c.Close() }

// BinaryFile is a stored file's metadata.
type BinaryFile struct {
	BinaryRef
	WorkspaceID string
	blob, store string
}

// runBinary tracks how much a run has written, for its limit.
type runBinary struct {
	mu     sync.Mutex
	loaded bool
	used   int64
}

// writeBinary stores a file for a run (job, in workspace) and refers the
// run to it. It reads body up to the largest file allowed, and fails past
// the file or the run limit.
func (m *Module) writeBinary(ctx context.Context, workspace, job string, track *runBinary, body io.Reader, name, mime string) (BinaryRef, error) {
	if inTenant(ctx) {
		return BinaryRef{}, errTenantFiles
	}
	if m.DB == nil && m.testIndex == nil {
		return BinaryRef{}, errNoBinaryStore
	}
	set := m.settings(ctx).Binary
	maxFile := set.maxFile()
	tmpDir := filepath.Join(m.binaryDir(), "tmp")
	if err := os.MkdirAll(tmpDir, 0700); err != nil {
		return BinaryRef{}, err
	}
	f, err := os.CreateTemp(tmpDir, "w-*")
	if err != nil {
		return BinaryRef{}, err
	}
	defer func() { f.Close(); os.Remove(f.Name()) }()
	encKey, idKey := m.binaryKeys()
	enc, err := newEncWriter(f, encKey)
	if err != nil {
		return BinaryRef{}, err
	}
	mac := hmac.New(sha256.New, idKey)
	n, err := io.Copy(io.MultiWriter(enc, mac), io.LimitReader(body, maxFile+1))
	if err != nil {
		return BinaryRef{}, err
	}
	if n > maxFile {
		return BinaryRef{}, &limitError{fmt.Sprintf("the file is over the %s limit for one file (an instance admin sets it under Settings → Flows → Binary Data)", mib(maxFile))}
	}
	if err = enc.Close(); err != nil {
		return BinaryRef{}, err
	}
	if track != nil {
		track.mu.Lock()
		defer track.mu.Unlock()
		if !track.loaded && job != "" {
			track.used = m.index().runUsed(ctx, job)
		}
		track.loaded = true
		if track.used+n > set.maxRun() {
			return BinaryRef{}, &limitError{fmt.Sprintf("the run's files would be over the %s limit for one run (an instance admin sets it under Settings → Flows → Binary Data)", mib(set.maxRun()))}
		}
	}
	key := hex.EncodeToString(mac.Sum(nil))
	store := storeName(set)
	idx := m.index()
	if !idx.hasBlob(ctx, key) {
		size, _ := f.Seek(0, io.SeekEnd)
		be, err := m.backend(ctx, store)
		if err != nil {
			return BinaryRef{}, err
		}
		if err = be.put(ctx, key, f, size); err != nil {
			return BinaryRef{}, fmt.Errorf("could not store the file: %w", err)
		}
		if err = idx.addBlob(ctx, key, store, n); err != nil {
			return BinaryRef{}, err
		}
	} else {
		// Refreshing the blob keeps the sweep from taking it while the new
		// file is being referred to.
		idx.touchBlob(ctx, key)
	}
	ref := BinaryRef{ID: uuid.NewString(), MimeType: cleanMime(mime), FileName: cleanFileName(name), Size: n}
	if err = idx.addFile(ctx, BinaryFile{BinaryRef: ref, WorkspaceID: workspace, blob: key, store: store}, job); err != nil {
		return BinaryRef{}, err
	}
	if track != nil {
		track.used += n
	}
	return ref, nil
}

func mib(n int64) string { return fmt.Sprintf("%d MiB", n>>20) }

// binaryFile reads a file's metadata; workspace, when set, must own it.
func (m *Module) binaryFile(ctx context.Context, id, workspace string) (BinaryFile, error) {
	if !uuidRe.MatchString(id) || (m.DB == nil && m.testIndex == nil) {
		return BinaryFile{}, errors.New("no such file")
	}
	f, err := m.index().file(ctx, id)
	if err != nil || (workspace != "" && f.WorkspaceID != workspace) {
		return BinaryFile{}, errors.New("no such file")
	}
	return f, nil
}

// openBinary opens a file's bytes.
func (m *Module) openBinary(ctx context.Context, f BinaryFile) (io.ReadCloser, error) {
	be, err := m.backend(ctx, f.store)
	if err != nil {
		return nil, err
	}
	rc, err := be.get(ctx, f.blob)
	if err != nil {
		// It may have moved to a new master key since f was read.
		if now, e := m.index().file(ctx, f.ID); e == nil && now.blob != f.blob {
			rc, err = be.get(ctx, now.blob)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("could not read the stored file: %w", err)
	}
	return newDecReader(rc, m.binaryReadKeys()...)
}

// readBinary reads a whole file into memory, up to limit bytes.
func (m *Module) readBinary(ctx context.Context, ref BinaryRef, workspace string, limit int64) ([]byte, BinaryFile, error) {
	f, err := m.binaryFile(ctx, ref.ID, workspace)
	if err != nil {
		return nil, f, fmt.Errorf("the file %q is not in the binary data store", ref.FileName)
	}
	if f.Size > limit {
		return nil, f, &limitError{fmt.Sprintf("%s is %s, over the %s a node reads into memory", nameOr(f.FileName), size(f.Size), mib(limit))}
	}
	rc, err := m.openBinary(ctx, f)
	if err != nil {
		return nil, f, err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, limit+1))
	return b, f, err
}

func nameOr(s string) string {
	if s == "" {
		return "The file"
	}
	return s
}

func size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

// binaryIDs are the file IDs items refer to.
func binaryIDs(outputs ...[][]Item) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, handles := range outputs {
		for _, items := range handles {
			for _, it := range items {
				for _, b := range it.Binary {
					if uuidRe.MatchString(b.ID) && !seen[b.ID] {
						seen[b.ID] = true
						out = append(out, b.ID)
					}
				}
			}
		}
	}
	return out
}

// referBinary refers a run (job) or a Flow to the files ids name, among
// the workspace's own: items can be edited by hand (pinned data), so an ID
// from another workspace gives nothing.
func (m *Module) referBinary(ctx context.Context, workspace, job, flow string, ids []string) {
	if len(ids) == 0 || m.DB == nil || !uuidRe.MatchString(workspace) {
		return
	}
	if uuidRe.MatchString(job) {
		_, _ = m.DB.Exec(ctx, `INSERT INTO flow_binary_refs(file_id,job_id) SELECT f.id,$2::text::uuid FROM flow_binary_files f
 WHERE f.id::text=ANY($1::text[]) AND f.workspace_id::text=$3 AND EXISTS(SELECT 1 FROM flow_runs WHERE job_id::text=$2::text) ON CONFLICT DO NOTHING`, ids, job, workspace)
	}
	if uuidRe.MatchString(flow) {
		_, _ = m.DB.Exec(ctx, `INSERT INTO flow_binary_refs(file_id,flow_id) SELECT f.id,$2::text::uuid FROM flow_binary_files f
 WHERE f.id::text=ANY($1::text[]) AND f.workspace_id::text=$3 ON CONFLICT DO NOTHING`, ids, flow, workspace)
	}
}

// RunBinarySweep removes unreferenced binary data hourly, until ctx ends.
func (m *Module) RunBinarySweep(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if files, blobs, err := m.SweepBinary(ctx, time.Now().Add(-binaryGrace)); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Flow binary data sweep failed", "error", err)
		} else if files+blobs > 0 {
			slog.InfoContext(ctx, "Flow binary data sweep removed files and stored blobs", "files", files, "blobs", blobs)
		}
	}
}

// SweepBinary removes files created before cutoff that no run or Flow
// refers to, then stored bytes created before cutoff that no file uses.
// Flows' references stay while the Flow exists or is in the trash.
func (m *Module) SweepBinary(ctx context.Context, cutoff time.Time) (files, blobs int64, err error) {
	if _, err = m.DB.Exec(ctx, `DELETE FROM flow_binary_refs r WHERE r.job_id IS NULL AND r.flow_id IS NOT NULL
 AND NOT EXISTS(SELECT 1 FROM flows f WHERE f.id=r.flow_id)
 AND NOT EXISTS(SELECT 1 FROM workspace_trash t WHERE t.kind='flow' AND t.item_id::text=r.flow_id::text)`); err != nil {
		return 0, 0, err
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM flow_binary_refs WHERE job_id IS NULL AND flow_id IS NULL`)
	// Other modules' files (EvidenceOwner) have no references; their module
	// removes them with ForgetEvidence.
	tag, err := m.DB.Exec(ctx, `DELETE FROM flow_binary_files f WHERE f.created_at<$1 AND f.workspace_id<>$2::uuid AND NOT EXISTS(SELECT 1 FROM flow_binary_refs r WHERE r.file_id=f.id)`, cutoff, EvidenceOwner)
	if err != nil {
		return 0, 0, err
	}
	files = tag.RowsAffected()
	rows, err := m.DB.Query(ctx, `SELECT hash,store FROM flow_binary_blobs b WHERE b.created_at<$1 AND NOT EXISTS(SELECT 1 FROM flow_binary_files f WHERE f.blob=b.hash) LIMIT 5000`, cutoff)
	if err != nil {
		return files, 0, err
	}
	type blob struct{ hash, store string }
	var gone []blob
	for rows.Next() {
		var b blob
		if rows.Scan(&b.hash, &b.store) == nil {
			gone = append(gone, b)
		}
	}
	rows.Close()
	for _, b := range gone {
		be, err := m.backend(ctx, b.store)
		if err != nil {
			continue
		}
		// The row goes first, in a statement that rechecks no file took
		// the blob meanwhile; bytes whose delete fails are only orphaned.
		tag, err := m.DB.Exec(ctx, `DELETE FROM flow_binary_blobs b WHERE hash=$1 AND created_at<$2 AND NOT EXISTS(SELECT 1 FROM flow_binary_files f WHERE f.blob=b.hash)`, b.hash, cutoff)
		if err != nil || tag.RowsAffected() == 0 {
			continue
		}
		if be.del(ctx, b.hash) == nil {
			blobs++
		}
	}
	if files+blobs > 0 {
		_, _ = m.DB.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES('retention','flow.binary.sweep',$1,'success')`, fmt.Sprintf("%d files, %d blobs", files, blobs))
	}
	return files, blobs, nil
}

// BinaryUsage is how much binary data is stored.
type BinaryUsage struct {
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"`
}

func (m *Module) binaryUsage(ctx context.Context) BinaryUsage {
	var u BinaryUsage
	_ = m.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM flow_binary_files),(SELECT COALESCE(sum(size),0) FROM flow_binary_blobs)`).Scan(&u.Files, &u.Bytes)
	return u
}

// checkStore writes, reads and removes a small blob in a store.
func (m *Module) checkStore(ctx context.Context, b BinarySettings) error {
	be, err := m.backend(ctx, storeName(b))
	if err != nil {
		return err
	}
	tmpDir := filepath.Join(m.binaryDir(), "tmp")
	if err = os.MkdirAll(tmpDir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(tmpDir, "t-*")
	if err != nil {
		return err
	}
	defer func() { f.Close(); os.Remove(f.Name()) }()
	data := []byte("wemanageit binary data store check " + time.Now().UTC().Format(time.RFC3339Nano))
	if _, err = f.Write(data); err != nil {
		return err
	}
	key := "ffff" + hex.EncodeToString(sha256Sum(data))
	if err = be.put(ctx, key, f, int64(len(data))); err != nil {
		return fmt.Errorf("could not write: %w", err)
	}
	rc, err := be.get(ctx, key)
	if err != nil {
		return fmt.Errorf("could not read back: %w", err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if string(got) != string(data) {
		return errors.New("what was read back differs from what was written")
	}
	if err = be.del(ctx, key); err != nil {
		return fmt.Errorf("could not remove the check file: %w", err)
	}
	return nil
}

func sha256Sum(b []byte) []byte {
	var h hash.Hash = sha256.New()
	h.Write(b)
	return h.Sum(nil)
}

var unsafeName = regexp.MustCompile(`[\x00-\x1f\x7f/\\]`)

func cleanFileName(s string) string {
	s = strings.TrimSpace(unsafeName.ReplaceAllString(s, "_"))
	if len(s) > 255 {
		s = s[:255]
	}
	return s
}

var mimeRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9!#$&^_.+-]{0,126}/[a-zA-Z0-9][a-zA-Z0-9!#$&^_.+-]{0,126}$`)

func cleanMime(s string) string {
	s = strings.ToLower(strings.TrimSpace(strings.SplitN(s, ";", 2)[0]))
	if !mimeRe.MatchString(s) {
		return "application/octet-stream"
	}
	return s
}

// binaryIndex records blobs and files: in Postgres, or in memory in tests.
type binaryIndex interface {
	hasBlob(ctx context.Context, hash string) bool
	addBlob(ctx context.Context, hash, store string, size int64) error
	touchBlob(ctx context.Context, hash string)
	// addFile records a file, and refers job (when a run) to it.
	addFile(ctx context.Context, f BinaryFile, job string) error
	file(ctx context.Context, id string) (BinaryFile, error)
	// runUsed is how much a run has written.
	runUsed(ctx context.Context, job string) int64
}

func (m *Module) index() binaryIndex {
	if m.testIndex != nil {
		return m.testIndex
	}
	return pgIndex{m}
}

type pgIndex struct{ m *Module }

func (p pgIndex) hasBlob(ctx context.Context, hash string) bool {
	var store string
	return p.m.DB.QueryRow(ctx, `SELECT store FROM flow_binary_blobs WHERE hash=$1`, hash).Scan(&store) == nil
}

func (p pgIndex) addBlob(ctx context.Context, hash, store string, size int64) error {
	_, err := p.m.DB.Exec(ctx, `INSERT INTO flow_binary_blobs(hash,store,size,key_id) VALUES($1,$2,$3,$4) ON CONFLICT (hash) DO UPDATE SET created_at=now()`, hash, store, size, p.m.binaryKeyID())
	return err
}

// touchBlob refreshes a blob, which keeps the sweep from taking it while a
// new file comes to use it.
func (p pgIndex) touchBlob(ctx context.Context, hash string) {
	_, _ = p.m.DB.Exec(ctx, `UPDATE flow_binary_blobs SET created_at=now() WHERE hash=$1`, hash)
}

func (p pgIndex) addFile(ctx context.Context, f BinaryFile, job string) error {
	var jobArg any
	if uuidRe.MatchString(job) {
		jobArg = job
	}
	if _, err := p.m.DB.Exec(ctx, `INSERT INTO flow_binary_files(id,blob,workspace_id,file_name,mime_type,size,created_job) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		f.ID, f.blob, f.WorkspaceID, f.FileName, f.MimeType, f.Size, jobArg); err != nil {
		return err
	}
	if jobArg != nil {
		_, _ = p.m.DB.Exec(ctx, `INSERT INTO flow_binary_refs(file_id,job_id) SELECT $1::text::uuid,$2::text::uuid WHERE EXISTS(SELECT 1 FROM flow_runs WHERE job_id::text=$2::text) ON CONFLICT DO NOTHING`, f.ID, job)
	}
	return nil
}

func (p pgIndex) file(ctx context.Context, id string) (BinaryFile, error) {
	var f BinaryFile
	err := p.m.DB.QueryRow(ctx, `SELECT f.id::text,f.file_name,f.mime_type,f.size,f.workspace_id::text,f.blob,b.store FROM flow_binary_files f JOIN flow_binary_blobs b ON b.hash=f.blob WHERE f.id::text=$1`, id).
		Scan(&f.ID, &f.FileName, &f.MimeType, &f.Size, &f.WorkspaceID, &f.blob, &f.store)
	return f, err
}

func (p pgIndex) runUsed(ctx context.Context, job string) int64 {
	var n int64
	if uuidRe.MatchString(job) {
		_ = p.m.DB.QueryRow(ctx, `SELECT COALESCE(sum(size),0) FROM flow_binary_files WHERE created_job::text=$1`, job).Scan(&n)
	}
	return n
}
