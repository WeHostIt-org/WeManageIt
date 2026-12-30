package storage

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/objectstore"
	"wemanageit/internal/platform"
)

// The gateway lets a run use its workspace's storage as if it were an S3
// bucket: DuckDB reads and writes s3://wmi-storage/<workspace>/<key> at
// Core, which passes it on to the S3, Azure or Google store the workspace
// chose. The bucket's credentials stay on Core; the run signs in with its
// own token, sent as the S3 session token.

const (
	// GatewayBucket is the bucket name runs use, and the gateway's path.
	GatewayBucket = "wmi-storage"
	// maxGateway bounds one file written through the gateway.
	maxGateway = 5 << 30
	// maxPart bounds one part of an upload in parts.
	maxPart = 1 << 30
	// keepParts is how long the parts of an unfinished upload stay.
	keepParts = 24 * time.Hour
)

// GatewayURL is where a workspace's file is in the gateway's bucket.
func GatewayURL(workspace, key string) string {
	return "s3://" + GatewayBucket + "/" + workspace + "/" + key
}

type s3Error struct {
	XMLName xml.Name `xml:"Error"`
	Code    string
	Message string
}

func refuse(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	_ = xml.NewEncoder(w).Encode(s3Error{Code: code, Message: message})
}

func answer(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/xml")
	_, _ = io.WriteString(w, xml.Header)
	_ = xml.NewEncoder(w).Encode(v)
}

// gatewayRole is what the run behind a token may do in the workspace: the
// least of the roles of who runs it and of who wrote its code.
func (m *Module) gatewayRole(ctx context.Context, token, workspace string) (platform.User, string) {
	if m.Verify == nil || !strings.HasPrefix(token, "wmia_") {
		return platform.User{}, ""
	}
	u, ok := m.Verify(ctx, token)
	if !ok {
		return u, ""
	}
	role := workspaces.Role(ctx, m.DB, workspace, u)
	for _, id := range m.Caps(ctx, token) {
		var a platform.User
		if m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, id).Scan(&a.ID, &a.Username, &a.Role) != nil {
			return u, ""
		}
		if other := workspaces.Role(ctx, m.DB, workspace, a); rank(other) < rank(role) {
			role = other
		}
	}
	return u, role
}

// Gateway serves /wmi-storage/.
func (m *Module) Gateway(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	path := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/"+GatewayBucket), "/")
	listing := path == "" && r.Method == http.MethodGet
	if listing {
		path = q.Get("prefix")
	}
	workspace, key, _ := strings.Cut(path, "/")
	if r.Method == http.MethodHead && workspace == "" {
		// Whether the bucket exists.
		return
	}
	token := r.Header.Get("X-Amz-Security-Token")
	u, role := m.gatewayRole(ctx, token, workspace)
	if role == "" {
		refuse(w, 403, "AccessDenied", "This run may not use the workspace's storage, or it has ended")
		return
	}
	need := map[string]string{http.MethodGet: "viewer", http.MethodHead: "viewer", http.MethodPut: "operator", http.MethodPost: "operator", http.MethodDelete: "operator"}[r.Method]
	if need == "" {
		refuse(w, 405, "MethodNotAllowed", "The gateway reads, writes, lists and deletes files")
		return
	}
	upload := q.Get("uploadId")
	if r.Method == http.MethodDelete && upload == "" {
		need = "developer"
	}
	if rank(role) < rank(need) {
		refuse(w, 403, "AccessDenied", "Your role in the workspace does not allow this")
		return
	}
	job := m.tokenJob(ctx, token)
	store, c, err := m.open(ctx, workspace, jobID(job))
	if err != nil {
		refuse(w, 409, "NoStorage", err.Error())
		return
	}
	if listing {
		m.gatewayList(w, r, store, c, workspace, key)
		return
	}
	if key, err = cleanKey(key); err != nil {
		refuse(w, 400, "InvalidArgument", err.Error())
		return
	}
	target := full(c.Prefix, key)
	failed := func(err error) {
		if errors.Is(err, objectstore.ErrNotFound) {
			refuse(w, 404, "NoSuchKey", "No file "+key+" in this workspace's storage")
			return
		}
		refuse(w, 502, "StoreRefused", err.Error())
	}
	switch r.Method {
	case http.MethodHead, http.MethodGet:
		o, err := store.Stat(ctx, target)
		if err != nil {
			failed(err)
			return
		}
		h := w.Header()
		h.Set("ETag", etag(o))
		h.Set("Accept-Ranges", "bytes")
		h.Set("Last-Modified", o.Modified.UTC().Format(http.TimeFormat))
		h.Set("Content-Type", "application/octet-stream")
		if r.Method == http.MethodHead {
			h.Set("Content-Length", strconv.FormatInt(o.Size, 10))
			return
		}
		from, length, part, ok := rangeOf(r.Header.Get("Range"), o.Size)
		if !ok {
			h.Set("Content-Range", fmt.Sprintf("bytes */%d", o.Size))
			refuse(w, 416, "InvalidRange", "The range is outside the file")
			return
		}
		var body io.ReadCloser
		if part {
			body, err = store.Range(ctx, target, from, length)
		} else {
			body, _, err = store.Get(ctx, target)
		}
		if err != nil {
			failed(err)
			return
		}
		defer body.Close()
		if from == 0 {
			// A file read in ranges counts once.
			m.readBy(ctx, workspace, key, job)
		}
		h.Set("Content-Length", strconv.FormatInt(length, 10))
		if part {
			h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, from+length-1, o.Size))
			w.WriteHeader(http.StatusPartialContent)
		}
		_, _ = io.Copy(w, body)
	case http.MethodPut:
		if r.Header.Get("X-Amz-Copy-Source") != "" {
			refuse(w, 501, "NotImplemented", "The gateway does not copy files")
			return
		}
		if upload != "" {
			m.uploadPart(w, r, workspace, key, upload)
			return
		}
		f, err := os.CreateTemp(m.partsDir(), "put-*")
		if err != nil {
			refuse(w, 500, "InternalError", "Core has no room for the file")
			return
		}
		defer os.Remove(f.Name())
		defer f.Close()
		sum := md5.New()
		size, err := io.Copy(io.MultiWriter(f, sum), io.LimitReader(r.Body, maxGateway+1))
		if err != nil || size > maxGateway {
			refuse(w, 400, "EntityTooLarge", "A file written by a run is at most 5 GiB")
			return
		}
		if _, err = f.Seek(0, io.SeekStart); err == nil {
			err = store.Put(ctx, target, f, size, r.Header.Get("Content-Type"))
		}
		if err != nil {
			failed(err)
			return
		}
		m.WrittenBy(ctx, workspace, key, size, r.Header.Get("Content-Type"), u.Username, job)
		w.Header().Set("ETag", `"`+hex.EncodeToString(sum.Sum(nil))+`"`)
	case http.MethodPost:
		switch {
		case q.Has("uploads"):
			m.startUpload(w, workspace, key)
		case upload != "":
			m.finishUpload(w, r, store, target, workspace, key, upload, u.Username, job)
		default:
			refuse(w, 501, "NotImplemented", "The gateway does not take this request")
		}
	case http.MethodDelete:
		if upload != "" {
			if dir, ok := m.uploadDir(workspace, key, upload); ok {
				_ = os.RemoveAll(dir)
			}
			w.WriteHeader(204)
			return
		}
		if err = store.Delete(ctx, target); err != nil {
			failed(err)
			return
		}
		_, _ = m.DB.Exec(ctx, `DELETE FROM storage_assets WHERE workspace_id::text=$1 AND key=$2`, workspace, key)
		w.WriteHeader(204)
	}
}

func etag(o objectstore.Object) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d", o.Key, o.Size, o.Modified.UnixNano())))
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

var byteRanges = regexp.MustCompile(`^bytes=(\d*)-(\d*)$`)

// rangeOf reads a Range header for a file of size bytes; part is false
// when the whole file is asked for.
func rangeOf(header string, size int64) (from, length int64, part, ok bool) {
	x := byteRanges.FindStringSubmatch(header)
	if header == "" || x == nil || x[1]+x[2] == "" {
		return 0, size, false, true
	}
	if x[1] == "" {
		n, err := strconv.ParseInt(x[2], 10, 64)
		if err != nil || n == 0 || size == 0 {
			return 0, 0, true, false
		}
		n = min(n, size)
		return size - n, n, true, true
	}
	from, err := strconv.ParseInt(x[1], 10, 64)
	if err != nil || from >= size {
		return 0, 0, true, false
	}
	to := size - 1
	if x[2] != "" {
		n, err := strconv.ParseInt(x[2], 10, 64)
		if err != nil || n < from {
			return 0, 0, true, false
		}
		to = min(n, to)
	}
	return from, to - from + 1, true, true
}

func (m *Module) tokenJob(ctx context.Context, token string) *string {
	sum := sha256.Sum256([]byte(token))
	var job string
	if m.DB.QueryRow(ctx, `SELECT job_id::text FROM action_tokens WHERE digest=$1`, hex.EncodeToString(sum[:])).Scan(&job) != nil {
		return nil
	}
	return &job
}

func (m *Module) readBy(ctx context.Context, workspace, key string, job *string) {
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO storage_assets(workspace_id,key,reads,read_job,read_at) VALUES($1,$2,1,$3,now())
 ON CONFLICT(workspace_id,key) DO UPDATE SET reads=storage_assets.reads+1,read_job=$3,read_at=now()`, workspace, key, job)
}

// WrittenBy records who wrote a file.
func (m *Module) WrittenBy(ctx context.Context, workspace, key string, size int64, contentType, user string, job *string) {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO storage_assets(workspace_id,key,size,content_type,written_by,written_job,written_at) VALUES($1,$2,$3,$4,$5,$6,now())
 ON CONFLICT(workspace_id,key) DO UPDATE SET size=$3,content_type=$4,written_by=$5,written_job=$6,written_at=now()`, workspace, key, size, contentType, user, job)
}

type listedObject struct {
	Key          string
	LastModified string
	ETag         string
	Size         int64
	StorageClass string
}

type listing struct {
	XMLName               xml.Name `xml:"ListBucketResult"`
	Xmlns                 string   `xml:"xmlns,attr"`
	Name                  string
	Prefix                string
	Delimiter             string `xml:",omitempty"`
	KeyCount              int
	MaxKeys               int
	IsTruncated           bool
	NextContinuationToken string         `xml:",omitempty"`
	EncodingType          string         `xml:",omitempty"`
	Contents              []listedObject `xml:"Contents"`
	CommonPrefixes        []struct{ Prefix string }
}

func (m *Module) gatewayList(w http.ResponseWriter, r *http.Request, store objectstore.Store, c Config, workspace, prefix string) {
	q := r.URL.Query()
	if strings.Contains(prefix, "..") {
		refuse(w, 400, "InvalidArgument", "The prefix has no .. parts")
		return
	}
	limit := 1000
	if n, err := strconv.Atoi(q.Get("max-keys")); err == nil && n > 0 && n < limit {
		limit = n
	}
	base := ""
	if c.Prefix != "" {
		base = c.Prefix + "/"
	}
	list, next, err := store.List(r.Context(), base+prefix, q.Get("continuation-token"), limit)
	if err != nil {
		refuse(w, 502, "StoreRefused", err.Error())
		return
	}
	encode := func(s string) string { return s }
	if q.Get("encoding-type") == "url" {
		encode = func(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "%2F", "/") }
	}
	delimiter := q.Get("delimiter")
	out := listing{Xmlns: "http://s3.amazonaws.com/doc/2006-03-01/", Name: GatewayBucket, Prefix: encode(workspace + "/" + prefix), Delimiter: encode(delimiter),
		MaxKeys: limit, IsTruncated: next != "", NextContinuationToken: next, EncodingType: q.Get("encoding-type")}
	seen := map[string]bool{}
	for _, o := range list {
		key := strings.TrimPrefix(o.Key, base)
		if delimiter != "" {
			if folder, _, cut := strings.Cut(strings.TrimPrefix(key, prefix), delimiter); cut {
				folder = workspace + "/" + prefix + folder + delimiter
				if !seen[folder] {
					seen[folder] = true
					out.CommonPrefixes = append(out.CommonPrefixes, struct{ Prefix string }{encode(folder)})
				}
				continue
			}
		}
		out.Contents = append(out.Contents, listedObject{Key: encode(workspace + "/" + key), Size: o.Size, ETag: etag(o),
			LastModified: o.Modified.UTC().Format("2006-01-02T15:04:05.000Z"), StorageClass: "STANDARD"})
	}
	out.KeyCount = len(out.Contents) + len(out.CommonPrefixes)
	answer(w, out)
}

// partsDir is where Core keeps what is being written until it is whole.
func (m *Module) partsDir() string {
	dir := m.Parts
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "wmi-storage-parts")
	}
	_ = os.MkdirAll(dir, 0o700)
	return dir
}

var uploadID = regexp.MustCompile(`^[0-9a-f-]{36}$`)

// uploadDir is an upload's folder. Its name covers the file it is for, so
// an ID is of no use for another file or workspace.
func (m *Module) uploadDir(workspace, key, id string) (string, bool) {
	if !uploadID.MatchString(id) {
		return "", false
	}
	sum := sha256.Sum256([]byte(workspace + "/" + key))
	dir := filepath.Join(m.partsDir(), "upload-"+id+"-"+hex.EncodeToString(sum[:8]))
	info, err := os.Stat(dir)
	return dir, err == nil && info.IsDir()
}

// sweepParts removes what unfinished writes left behind.
func (m *Module) sweepParts() {
	dir := m.partsDir()
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > keepParts {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}

func (m *Module) startUpload(w http.ResponseWriter, workspace, key string) {
	m.sweepParts()
	id := platform.ID()
	dir, _ := m.uploadDir(workspace, key, id)
	if err := os.Mkdir(dir, 0o700); err != nil {
		refuse(w, 500, "InternalError", "Core has no room for the upload")
		return
	}
	answer(w, struct {
		XMLName               xml.Name `xml:"InitiateMultipartUploadResult"`
		Bucket, Key, UploadId string
	}{Bucket: GatewayBucket, Key: workspace + "/" + key, UploadId: id})
}

func (m *Module) uploadPart(w http.ResponseWriter, r *http.Request, workspace, key, id string) {
	dir, ok := m.uploadDir(workspace, key, id)
	number, err := strconv.Atoi(r.URL.Query().Get("partNumber"))
	if !ok || err != nil || number < 1 || number > 10000 {
		refuse(w, 404, "NoSuchUpload", "The upload does not exist or has ended")
		return
	}
	f, err := os.CreateTemp(dir, "tmp-*")
	if err != nil {
		refuse(w, 500, "InternalError", "Core has no room for the part")
		return
	}
	defer f.Close()
	sum := md5.New()
	size, err := io.Copy(io.MultiWriter(f, sum), io.LimitReader(r.Body, maxPart+1))
	if err == nil && size <= maxPart {
		err = os.Rename(f.Name(), filepath.Join(dir, fmt.Sprintf("part-%05d", number)))
	}
	if err != nil || size > maxPart {
		_ = os.Remove(f.Name())
		refuse(w, 400, "IncompleteBody", "The part was not received whole")
		return
	}
	w.Header().Set("ETag", `"`+hex.EncodeToString(sum.Sum(nil))+`"`)
}

func (m *Module) finishUpload(w http.ResponseWriter, r *http.Request, store objectstore.Store, target, workspace, key, id, user string, job *string) {
	dir, ok := m.uploadDir(workspace, key, id)
	if !ok {
		refuse(w, 404, "NoSuchUpload", "The upload does not exist or has ended")
		return
	}
	var in struct {
		Part []struct{ PartNumber int }
	}
	if err := xml.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&in); err != nil || len(in.Part) == 0 {
		refuse(w, 400, "MalformedXML", "Name the parts of the upload")
		return
	}
	sort.Slice(in.Part, func(i, j int) bool { return in.Part[i].PartNumber < in.Part[j].PartNumber })
	var readers []io.Reader
	var size int64
	for _, p := range in.Part {
		f, err := os.Open(filepath.Join(dir, fmt.Sprintf("part-%05d", p.PartNumber)))
		if err != nil {
			refuse(w, 400, "InvalidPart", fmt.Sprintf("Part %d was not uploaded", p.PartNumber))
			return
		}
		defer f.Close()
		if info, err := f.Stat(); err == nil {
			size += info.Size()
		}
		readers = append(readers, f)
	}
	if size > maxGateway {
		refuse(w, 400, "EntityTooLarge", "A file written by a run is at most 5 GiB")
		return
	}
	if err := store.Put(r.Context(), target, io.MultiReader(readers...), size, "application/octet-stream"); err != nil {
		refuse(w, 502, "StoreRefused", err.Error())
		return
	}
	_ = os.RemoveAll(dir)
	m.WrittenBy(r.Context(), workspace, key, size, "", user, job)
	sum := sha256.Sum256([]byte(id))
	answer(w, struct {
		XMLName                     xml.Name `xml:"CompleteMultipartUploadResult"`
		Location, Bucket, Key, ETag string
	}{Bucket: GatewayBucket, Key: workspace + "/" + key, ETag: `"` + hex.EncodeToString(sum[:16]) + `"`})
}
