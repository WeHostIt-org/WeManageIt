package docs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

// An uploaded archive is stored as it arrives, in chunks of importChunk
// bytes (docs_import_chunks), and read back entry by entry through
// chunkReader: neither the upload nor the import holds the archive in
// memory, only a chunk and the file being read.

const (
	importChunk = 1 << 20
	// maxSpools is how many archive uploads the server takes at once.
	maxSpools = 4
)

// spools limits the archive uploads arriving at once.
var spools = make(chan struct{}, maxSpools)

// spoolUpload stores body, at most limit bytes, as the chunks of job id.
// The first bytes must be those of an archive (errNotArchive otherwise).
// Each chunk is written as it fills, at the pace the upload arrives (at
// least minUploadRate after uploadGrace). On an error the chunks written
// are removed again.
func (m *Module) spoolUpload(ctx context.Context, w http.ResponseWriter, body io.Reader, t int64, id string, limit int64) (size int64, err error) {
	select {
	case spools <- struct{}{}:
	default:
		return 0, errUploadBusy
	}
	defer func() { <-spools }()
	wait, cancel := context.WithTimeout(ctx, uploadWait)
	ok := uploads.more(wait, importChunk)
	cancel()
	if !ok {
		return 0, errUploadBusy
	}
	defer uploads.less(importChunk)
	defer func() {
		if err != nil {
			m.dropChunks(context.WithoutCancel(ctx), t, id)
		}
	}()
	rc := http.NewResponseController(w)
	defer func() { _ = rc.SetReadDeadline(time.Time{}) }()
	start := time.Now()
	buf := make([]byte, importChunk)
	fill, n := 0, 0
	flush := func() error {
		if fill == 0 {
			return nil
		}
		if n == 0 {
			if _, _, err := readArchiveHead(buf[:fill]); err != nil {
				return err
			}
		}
		if _, err := m.DB.Exec(ctx, `INSERT INTO docs_import_chunks(tenant_id,job_id,n,data) VALUES($1,$2,$3,$4)`, t, id, n, buf[:fill]); err != nil {
			return err
		}
		n++
		fill = 0
		return nil
	}
	for {
		if size > limit {
			return size, errors.New("too large")
		}
		deadline := start.Add(uploadGrace + time.Duration(float64(size+32<<10)/float64(minUploadRate)*float64(time.Second)))
		_ = rc.SetReadDeadline(deadline)
		k, rerr := body.Read(buf[fill:min(fill+32<<10, importChunk)])
		fill += k
		size += int64(k)
		if time.Now().After(deadline) {
			return size, errUploadSlow
		}
		// Every chunk but the last is full; the archive's head is checked
		// with the first.
		if fill == importChunk || rerr == io.EOF {
			if err := flush(); err != nil {
				return size, err
			}
		}
		if rerr == io.EOF {
			if size > limit {
				return size, errors.New("too large")
			}
			return size, nil
		}
		if rerr != nil {
			var ne net.Error
			if errors.As(rerr, &ne) && ne.Timeout() {
				return size, errUploadSlow
			}
			return size, rerr
		}
	}
}

// dropChunks removes a job's stored archive once it is read or the job
// ends: the archive was the upload's copy, never a page or a file of the
// space.
func (m *Module) dropChunks(ctx context.Context, t int64, id string) {
	_, _ = m.DB.Exec(ctx, `DELETE FROM docs_import_chunks WHERE tenant_id=$1 AND job_id=$2`, t, id)
}

// storedArchive opens the stored archive of job id; ok is false when the
// job has none (an import from before archives were stored in chunks).
func storedArchive(ctx context.Context, tx pgx.Tx, t int64, id string) (ra io.ReaderAt, size int64, ok bool, err error) {
	var count, last int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(octet_length(data)),0),count(*),COALESCE(max(n),-1) FROM docs_import_chunks WHERE tenant_id=$1 AND job_id=$2`, t, id).Scan(&size, &count, &last); err != nil {
		return nil, 0, false, err
	}
	if count == 0 {
		return nil, 0, false, nil
	}
	if last+1 != count {
		return nil, 0, false, plain("The uploaded archive is incomplete; upload it again")
	}
	return &chunkReader{size: size, cur: -1, fetch: func(n int64) ([]byte, error) {
		var b []byte
		err := tx.QueryRow(ctx, `SELECT data FROM docs_import_chunks WHERE tenant_id=$1 AND job_id=$2 AND n=$3`, t, id, n).Scan(&b)
		return b, err
	}}, size, true, nil
}

// chunkReader reads a stored archive one chunk at a time, keeping only
// the chunk last read. It is not safe for use by more than one reader at
// once.
type chunkReader struct {
	size  int64
	fetch func(n int64) ([]byte, error)
	cur   int64
	buf   []byte
}

func (c *chunkReader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("negative offset")
	}
	done := 0
	for done < len(p) && off < c.size {
		idx := off / importChunk
		if idx != c.cur {
			b, err := c.fetch(idx)
			if err != nil {
				return done, err
			}
			if want := min(int64(importChunk), c.size-idx*importChunk); int64(len(b)) != want {
				return done, fmt.Errorf("stored archive chunk %d holds %d bytes, not %d", idx, len(b), want)
			}
			c.buf, c.cur = b, idx
		}
		k := copy(p[done:], c.buf[off-idx*importChunk:])
		done += k
		off += int64(k)
	}
	if done < len(p) {
		return done, io.EOF
	}
	return done, nil
}
