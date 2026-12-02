package fileshare

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/filechannel"
	"wemanageit/internal/hostinfo"
	"wemanageit/internal/platform"
)

// MaxChunk bounds one piece of a resumable upload.
const MaxChunk = 64 << 20

// partLife is how long an unfinished upload can be resumed.
const partLife = 24 * time.Hour

// Upload is a resumable upload in progress.
type Upload struct {
	ID       string `json:"id"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Received int64  `json:"received"`
}

// UploadOptions are kept with an upload for its commit: Create refuses to
// replace a file, Mode is a new file's octal mode.
type UploadOptions struct {
	Create bool   `json:"create,omitempty"`
	Mode   string `json:"mode,omitempty"`
}

type part struct {
	Upload
	env, share, user, name string
	state                  []byte
	options                UploadOptions
	// stale: last touched more than partLife ago (findPart only).
	stale bool
}

// dbError logs a database error and returns one that says nothing about
// the database to the client.
func dbError(err error) error {
	var h *hostinfo.Error
	if err == nil || errors.As(err, &h) {
		return err
	}
	slog.Error("File uploads: database error", "error", err)
	return &hostinfo.Error{Status: 500, Message: "Could not record the upload; try again"}
}

func (p part) partPath() string { return path.Join(path.Dir(p.Path), p.name) }

func newPartName() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hostinfo.PartPrefix + hex.EncodeToString(b[:])
}

func nullable(id string) any {
	if id == "" {
		return nil
	}
	return id
}

func freshState() []byte {
	b, _ := sha256.New().(encoding.BinaryMarshaler).MarshalBinary()
	return b
}

func restore(state []byte) (hash.Hash, error) {
	h := sha256.New()
	if err := h.(encoding.BinaryUnmarshaler).UnmarshalBinary(state); err != nil {
		return nil, err
	}
	return h, nil
}

// StartUpload begins, or resumes, an upload of size bytes to p on an
// agent-managed server (env, through agent) for a user. The same user
// starting the same path and size again within a day resumes where the
// part file stands. With opts.Create an existing file is refused at once.
func (m *Module) StartUpload(ctx context.Context, agent, env, user, p string, size int64, opts UploadOptions) (Upload, error) {
	return m.startUpload(ctx, place{agent: agent, root: "/", env: env}, user, p, size, opts)
}

// place is where an upload's part file lives: a server's host root (the
// Files tab) or a share's folder on it.
type place struct {
	agent, root, env, share string
}

func (pl place) channel(ctx context.Context, m *Module) (*filechannel.Client, func(), error) {
	return m.ChannelAt(ctx, pl.agent, pl.root, false)
}

func (m *Module) startUpload(ctx context.Context, pl place, user, p string, size int64, opts UploadOptions) (Upload, error) {
	clean, err := target(p)
	if err != nil {
		return Upload{}, err
	}
	if size < 0 {
		return Upload{}, &hostinfo.Error{Status: 400, Message: "Size must not be negative"}
	}
	if _, err = parseMode(opts.Mode); err != nil {
		return Upload{}, err
	}
	c, release, err := pl.channel(ctx, m)
	if err != nil {
		return Upload{}, err
	}
	defer release()
	if info, err := c.Stat(path.Dir(clean)); err != nil || !info.IsDir() {
		if err == nil {
			err = &hostinfo.Error{Status: 400, Message: "The folder to upload into is not a folder"}
		}
		return Upload{}, filechannel.HostError(err)
	}
	if opts.Create {
		if _, err := c.Lstat(clean); err == nil {
			return Upload{}, &hostinfo.Error{Status: 409, Message: "A file or folder with that name already exists"}
		}
	}
	old, err := m.findPart(ctx, pl, user, clean)
	if err != nil {
		return Upload{}, dbError(err)
	}
	if old != nil {
		// A part older than partLife may be swept at any moment: start anew.
		if !old.stale && old.Size == size && old.options == opts {
			// Resume when the part holds at least what Core counted.
			if info, err := c.Lstat(old.partPath()); err == nil && info.Mode().IsRegular() && info.Size() >= old.Received {
				_, _ = m.DB.Exec(ctx, `UPDATE file_upload_parts SET touched_at=now() WHERE id=$1`, old.ID)
				return old.Upload, nil
			}
		}
		_ = c.RemovePart(ctx, old.partPath())
		if _, err = m.DB.Exec(ctx, `DELETE FROM file_upload_parts WHERE id=$1`, old.ID); err != nil {
			return Upload{}, dbError(err)
		}
	}
	np := part{Upload: Upload{ID: platform.ID(), Path: clean, Size: size}, env: pl.env, share: pl.share, user: user, name: newPartName(), state: freshState(), options: opts}
	f, err := c.OpenFile(np.partPath(), os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return Upload{}, filechannel.HostError(err)
	}
	if err = f.Close(); err != nil {
		return Upload{}, filechannel.HostError(err)
	}
	options, _ := json.Marshal(opts)
	if _, err = m.DB.Exec(ctx, `INSERT INTO file_upload_parts(id,environment_id,share_id,user_id,path,part_name,size,received,sha256_state,options) VALUES($1,$2,$3,$4,$5,$6,$7,0,$8,$9)`,
		np.ID, pl.env, nullable(pl.share), nullable(user), clean, np.name, size, np.state, options); err != nil {
		_ = c.RemovePart(ctx, np.partPath())
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			return Upload{}, &hostinfo.Error{Status: 409, Message: "An upload of this file is starting in another request; try again"}
		}
		return Upload{}, dbError(err)
	}
	return np.Upload, nil
}

const partColumns = `id,path,size,received,coalesce(environment_id::text,''),coalesce(share_id::text,''),coalesce(user_id::text,''),part_name,sha256_state,options FROM file_upload_parts`

func scanPart(row pgx.Row) (*part, error) {
	var p part
	var options []byte
	err := row.Scan(&p.ID, &p.Path, &p.Size, &p.Received, &p.env, &p.share, &p.user, &p.name, &p.state, &options)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(options, &p.options)
	return &p, nil
}

// findPart finds the user's upload to p, of any age (the unique index
// covers stale ones too); stale says whether it is past partLife.
func (m *Module) findPart(ctx context.Context, pl place, user, p string) (*part, error) {
	var stale bool
	found, err := scanPart(m.DB.QueryRow(ctx, `SELECT `+partColumns+` WHERE ((share_id IS NULL AND $4='' AND environment_id=$1) OR share_id::text=$4) AND path=$2 AND user_id IS NOT DISTINCT FROM $3`,
		pl.env, p, nullable(user), pl.share))
	if err != nil || found == nil {
		return found, err
	}
	if err = m.DB.QueryRow(ctx, `SELECT touched_at<now()-$2::interval FROM file_upload_parts WHERE id=$1`, found.ID, lifeInterval()).Scan(&stale); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	found.stale = stale
	return found, nil
}

func lifeInterval() string { return fmt.Sprintf("%d seconds", int(partLife.Seconds())) }

func (m *Module) getPart(ctx context.Context, pl place, user, id string) (*part, error) {
	if !uuidPattern.MatchString(id) {
		return nil, &hostinfo.Error{Status: 404, Message: "Upload not found"}
	}
	p, err := scanPart(m.DB.QueryRow(ctx, `SELECT `+partColumns+` WHERE id=$1 AND ((share_id IS NULL AND $4='' AND environment_id=$2) OR share_id::text=$4) AND user_id IS NOT DISTINCT FROM $3`, id, pl.env, nullable(user), pl.share))
	err = dbError(err)
	if err == nil && p == nil {
		err = &hostinfo.Error{Status: 404, Message: "Upload not found; start it again"}
	}
	return p, err
}

var errTooLarge = &hostinfo.Error{Status: 413, Message: "The piece goes past the upload's size, or is larger than 64 MiB"}

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// lockUpload lets one request at a time write to an upload.
func (m *Module) lockUpload(id string) (func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.uploading == nil {
		m.uploading = map[string]bool{}
	}
	if m.uploading[id] {
		return nil, &hostinfo.Error{Status: 409, Message: "This upload is already receiving data"}
	}
	m.uploading[id] = true
	return func() {
		m.mu.Lock()
		delete(m.uploading, id)
		m.mu.Unlock()
	}, nil
}

// Offset is the 409 answer to a piece sent for the wrong offset: where the
// upload stands.
type Offset struct {
	Received int64
}

func (o *Offset) Error() string {
	return fmt.Sprintf("The upload stands at %d bytes; send the rest from there", o.Received)
}

// WriteUpload appends a piece of at most MaxChunk bytes at offset, which
// must be what the upload has received so far (an *Offset error says what
// that is). length is the piece's size when known (Content-Length), or -1.
// A piece that would go past the upload's size is refused (413) before
// anything past the size is written, so sending the right piece again
// still completes the upload.
func (m *Module) WriteUpload(ctx context.Context, agent, env, user, id string, offset, length int64, body io.Reader) (Upload, error) {
	return m.writeUpload(ctx, place{agent: agent, root: "/", env: env}, user, id, offset, length, body)
}

func (m *Module) writeUpload(ctx context.Context, pl place, user, id string, offset, length int64, body io.Reader) (Upload, error) {
	unlock, err := m.lockUpload(id)
	if err != nil {
		return Upload{}, err
	}
	defer unlock()
	p, err := m.getPart(ctx, pl, user, id)
	if err != nil {
		return Upload{}, err
	}
	if offset != p.Received {
		return p.Upload, &Offset{Received: p.Received}
	}
	limit := min(p.Size-p.Received, MaxChunk)
	if length > limit {
		return p.Upload, errTooLarge
	}
	h, err := restore(p.state)
	if err != nil {
		return Upload{}, err
	}
	c, release, err := pl.channel(ctx, m)
	if err != nil {
		return Upload{}, err
	}
	defer release()
	f, err := c.OpenFile(p.partPath(), os.O_WRONLY)
	if err != nil {
		return Upload{}, filechannel.HostError(err)
	}
	if _, err = f.Seek(offset, io.SeekStart); err != nil {
		f.Close()
		return Upload{}, err
	}
	// Never more than the rest of the upload is written; one byte more in
	// the body refuses the piece, uncounted.
	n, err := f.ReadFromWithConcurrency(io.TeeReader(&io.LimitedReader{R: body, N: limit}, h), 64)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n == limit {
		var probe [1]byte
		if k, _ := io.ReadFull(body, probe[:]); k > 0 {
			err = errTooLarge
		}
	}
	if err != nil {
		// What was written is not counted; the piece is sent again.
		return p.Upload, filechannel.HostError(err)
	}
	state, _ := h.(encoding.BinaryMarshaler).MarshalBinary()
	// Counted only from where this request found it: another Core taking
	// the same piece at once counts it once, and the other gets a 409.
	tag, err := m.DB.Exec(ctx, `UPDATE file_upload_parts SET received=$2,sha256_state=$3,touched_at=now() WHERE id=$1 AND received=$4`, p.ID, p.Received+n, state, p.Received)
	if err != nil {
		return Upload{}, dbError(err)
	}
	if tag.RowsAffected() == 0 {
		now, err := m.getPart(ctx, pl, user, id)
		if err != nil {
			return Upload{}, err
		}
		return now.Upload, &Offset{Received: now.Received}
	}
	p.Received += n
	return p.Upload, nil
}

// CommitUpload checks a complete upload against the agent's digest of the
// part file (and against sha256, the client's, when given) and puts it in
// place. It returns the new file and how many bytes it has.
func (m *Module) CommitUpload(ctx context.Context, agent, env, user, id, sha string) (*hostinfo.Entry, Upload, error) {
	return m.commitUpload(ctx, place{agent: agent, root: "/", env: env}, user, id, sha)
}

func (m *Module) commitUpload(ctx context.Context, pl place, user, id, sha string) (*hostinfo.Entry, Upload, error) {
	unlock, err := m.lockUpload(id)
	if err != nil {
		return nil, Upload{}, err
	}
	defer unlock()
	p, err := m.getPart(ctx, pl, user, id)
	if err != nil {
		return nil, Upload{}, err
	}
	if p.Received != p.Size {
		return nil, p.Upload, &Offset{Received: p.Received}
	}
	h, err := restore(p.state)
	if err != nil {
		return nil, p.Upload, err
	}
	want := hex.EncodeToString(h.Sum(nil))
	if sha != "" && !strings.EqualFold(sha, want) {
		return nil, p.Upload, &hostinfo.Error{Status: 409, Message: "The file Core received differs from the one sent (SHA-256); upload it again"}
	}
	c, release, err := pl.channel(ctx, m)
	if err != nil {
		return nil, p.Upload, err
	}
	defer release()
	entry, err := m.finish(ctx, c, p.partPath(), p.Path, p.Size, want, hostinfo.Change{Create: p.options.Create, Mode: p.options.Mode})
	var refused *hostinfo.Error
	if err != nil && !errors.As(err, &refused) {
		// The channel broke: the part stays for another try.
		return nil, p.Upload, err
	}
	if _, derr := m.DB.Exec(ctx, `DELETE FROM file_upload_parts WHERE id=$1`, p.ID); derr != nil && err == nil {
		err = dbError(derr)
	}
	return entry, p.Upload, err
}

// AbortUpload ends an upload the user cancelled: its part file is removed
// from the server and the upload forgotten. An upload already gone is not
// an error.
func (m *Module) AbortUpload(ctx context.Context, agent, env, user, id string) error {
	return m.abortUpload(ctx, place{agent: agent, root: "/", env: env}, user, id)
}

func (m *Module) abortUpload(ctx context.Context, pl place, user, id string) error {
	unlock, err := m.lockUpload(id)
	if err != nil {
		return err
	}
	defer unlock()
	p, err := m.getPart(ctx, pl, user, id)
	var h *hostinfo.Error
	if errors.As(err, &h) && h.Status == 404 {
		return nil
	}
	if err != nil {
		return err
	}
	c, release, err := pl.channel(ctx, m)
	if err != nil {
		return err
	}
	defer release()
	if err = c.RemovePart(ctx, p.partPath()); err != nil {
		return filechannel.HostError(err)
	}
	if _, err = m.DB.Exec(ctx, `DELETE FROM file_upload_parts WHERE id=$1`, p.ID); err != nil {
		return dbError(err)
	}
	return nil
}

// finish verifies a part on the agent against the digest Core computed and
// commits it; a part that is refused is removed.
func (m *Module) finish(ctx context.Context, c *filechannel.Client, partPath, target string, size int64, want string, change hostinfo.Change) (*hostinfo.Entry, error) {
	got, n, err := c.Hash(ctx, partPath, 0, -1)
	if err != nil {
		return nil, err
	}
	if n != size || got != want {
		_ = c.RemovePart(ctx, partPath)
		return nil, &hostinfo.Error{Status: 409, Message: "The file did not arrive intact on the server; upload it again"}
	}
	entry, err := c.Commit(ctx, partPath, target, change)
	if err != nil {
		var h *hostinfo.Error
		if errors.As(err, &h) {
			_ = c.RemovePart(ctx, partPath)
		}
		return nil, err
	}
	return entry, nil
}

// Stream writes body to p in one go, without a size limit: into a part
// file, verified and committed with c's checks (Create, Expect, Mode). It
// returns the new file and the bytes written.
func (m *Module) Stream(ctx context.Context, agent, p string, change hostinfo.Change, body io.Reader) (*hostinfo.Entry, int64, error) {
	clean, err := target(p)
	if err != nil {
		return nil, 0, err
	}
	c, release, err := m.Channel(ctx, agent, false)
	if err != nil {
		return nil, 0, err
	}
	defer release()
	partPath := path.Join(path.Dir(clean), newPartName())
	f, err := c.OpenFile(partPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return nil, 0, filechannel.HostError(err)
	}
	h := sha256.New()
	n, err := f.ReadFromWithConcurrency(io.TeeReader(body, h), 64)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		_ = c.RemovePart(rctx, partPath)
		cancel()
		return nil, n, filechannel.HostError(err)
	}
	entry, err := m.finish(ctx, c, partPath, clean, n, hex.EncodeToString(h.Sum(nil)), change)
	return entry, n, err
}

// Sweep removes upload parts left for more than a day, through their
// server's channel, and forgets those it cannot reach after a week (the
// part file, hidden, stays on the server). Parts on servers where Host
// Management or Allow File Changes is off are left, files and rows, until
// both are on again: the agent is not sent changes then. A server that
// cannot be reached is tried once per sweep, and at most 20 of a server's
// parts are taken in one sweep, so one server never holds up the others.
func (m *Module) Sweep(ctx context.Context) error {
	rows, err := m.DB.Query(ctx, `SELECT `+partColumns+` WHERE id IN (
 SELECT id FROM (SELECT f.id, row_number() OVER (PARTITION BY f.environment_id ORDER BY f.touched_at) n
  FROM file_upload_parts f
  JOIN host_management hm ON hm.environment_id=f.environment_id AND hm.enabled
  JOIN host_file_changes fc ON fc.environment_id=f.environment_id AND fc.allowed
  WHERE f.touched_at<now()-$1::interval) ranked WHERE n<=20)
 ORDER BY touched_at LIMIT 1000`, lifeInterval())
	if err != nil {
		return err
	}
	var stale []*part
	for rows.Next() {
		p, err := scanPart(rows)
		if err != nil {
			rows.Close()
			return err
		}
		stale = append(stale, p)
	}
	rows.Close()
	unreachable := map[string]bool{}
	for _, p := range stale {
		if ctx.Err() != nil {
			return nil
		}
		var endpoint, root string
		var old bool
		if err = m.DB.QueryRow(ctx, `SELECT e.endpoint, f.touched_at<now()-interval '7 days', coalesce(s.path,'/') FROM file_upload_parts f JOIN environments e ON e.id=f.environment_id
 LEFT JOIN file_shares s ON s.id=f.share_id WHERE f.id=$1`, p.ID).Scan(&endpoint, &old, &root); err != nil {
			continue
		}
		removed := false
		if agent, ok := strings.CutPrefix(endpoint, "agent://"); ok && !unreachable[agent] {
			wait, cancel := context.WithTimeout(ctx, time.Minute)
			c, release, err := m.ChannelAt(wait, agent, root, false)
			if err == nil {
				removed = c.RemovePart(wait, p.partPath()) == nil
				release()
			} else {
				unreachable[agent] = true
			}
			cancel()
		}
		if removed || old {
			if _, err = m.DB.Exec(ctx, `DELETE FROM file_upload_parts WHERE id=$1`, p.ID); err != nil {
				return err
			}
			if !removed {
				slog.WarnContext(ctx, "Forgot upload part: the server was not reachable for a week", "part", p.name, "server_id", p.env)
			}
		}
	}
	return nil
}

// target checks an upload's path on Core: absolute, clean and not the
// root. The agent applies the rest of hostinfo's rules (system folders,
// protected paths, links) when it writes and commits.
func target(p string) (string, error) {
	clean, err := hostinfo.CleanPath(p)
	if err != nil {
		return "", err
	}
	if clean == "/" {
		return "", &hostinfo.Error{Status: 400, Message: "The root folder cannot be changed"}
	}
	return clean, nil
}

// parseMode checks an octal mode as hostinfo does.
func parseMode(s string) (string, error) {
	if s == "" {
		return s, nil
	}
	for _, c := range s {
		if c < '0' || c > '7' {
			return "", &hostinfo.Error{Status: 400, Message: "Mode must be octal, such as 0644"}
		}
	}
	if len(s) > 4 {
		return "", &hostinfo.Error{Status: 400, Message: "Mode must be octal, such as 0644"}
	}
	return s, nil
}
