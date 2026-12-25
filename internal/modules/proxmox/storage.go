package proxmox

// Storage (Phase 4): what each node's storages hold and how full they are,
// downloads from a URL and uploads through Core, deleting ISOs, container
// templates, snippets, import images and backups, and the cluster's storage
// definitions. Guest disks are left to the guests: they are not deleted
// here.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"wemanageit/internal/platform/perfcache"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

func (m *Module) registerStorage(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox/{id}/nodes/{node}/storage", m.nodeStorage)
	mux.HandleFunc("GET /api/proxmox/{id}/nodes/{node}/storage/{storage}/content", m.storageContent)
	mux.HandleFunc("POST /api/proxmox/{id}/nodes/{node}/storage/{storage}/download", m.storageDownload)
	mux.HandleFunc("POST /api/proxmox/{id}/nodes/{node}/storage/{storage}/upload", m.storageUpload)
	mux.HandleFunc("DELETE /api/proxmox/{id}/nodes/{node}/storage/{storage}/content", m.storageDelete)
	mux.HandleFunc("GET /api/proxmox/{id}/storage-definitions", m.storageDefinitions)
	mux.HandleFunc("POST /api/proxmox/{id}/storage-definitions", m.addStorage)
	mux.HandleFunc("DELETE /api/proxmox/{id}/storage-definitions/{storage}", m.removeStorage)
	m.Jobs.Handle("proxmox.storage-download", m.runStorageDownload)
}

// NodeStorage is a storage as one node sees it.
type NodeStorage struct {
	Storage string   `json:"storage"`
	Type    string   `json:"type"`
	Content []string `json:"content"`
	Active  bool     `json:"active"`
	Enabled bool     `json:"enabled"`
	Shared  bool     `json:"shared"`
	Used    int64    `json:"used"`
	Avail   int64    `json:"avail"`
	Total   int64    `json:"total"`
}

// ContentItem is one volume on a storage.
type ContentItem struct {
	VolID     string     `json:"volid"`
	Content   string     `json:"content"`
	Format    string     `json:"format"`
	Size      int64      `json:"size"`
	Created   *time.Time `json:"created"`
	VMID      int        `json:"vmid,omitempty"`
	Notes     string     `json:"notes,omitempty"`
	Protected bool       `json:"protected,omitempty"`
	// Removable is false for guest disks, which belong to their guest.
	Removable bool `json:"removable"`
}

var (
	volID       = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,62}:[A-Za-z0-9_./+-]{1,255}$`)
	volumeFile  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]{0,200}$`)
	checksumHex = regexp.MustCompile(`^[0-9a-fA-F]{32,128}$`)
	// What may be downloaded or uploaded, and what may be deleted.
	transferContent = []string{"iso", "vztmpl", "import"}
	removable       = []string{"iso", "vztmpl", "import", "backup", "snippets"}
	contentKinds    = []string{"images", "rootdir", "vztmpl", "iso", "backup", "snippets", "import"}
	storageTypes    = []string{"dir", "nfs", "cifs", "lvmthin", "zfspool", "pbs"}
)

// storageFor checks the node and the storage against the inventory: the
// node is the cluster's, and the storage is on it (or shared).
func (m *Module) storageFor(w http.ResponseWriter, r *http.Request, withStorage bool) (inv Inventory, ok bool) {
	if !platform.RequireRole(w, r, "admin") {
		return inv, false
	}
	node, storage := r.PathValue("node"), r.PathValue("storage")
	if !nodeName.MatchString(node) || withStorage && !storageName.MatchString(storage) {
		platform.Error(w, 400, "Choose a node and a storage")
		return inv, false
	}
	inv, err := m.Inventory(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 409, "Discover the cluster first")
		return inv, false
	}
	if !slices.ContainsFunc(inv.Nodes, func(n Node) bool { return n.Name == node }) {
		platform.Error(w, 404, "No node "+node+" in the cluster")
		return inv, false
	}
	if withStorage && !slices.ContainsFunc(inv.Storage, func(s Storage) bool { return s.Name == storage && (s.Node == node || s.Shared) }) {
		platform.Error(w, 404, "No storage "+storage+" on "+node)
		return inv, false
	}
	return inv, true
}

func nodeStoragePath(r *http.Request) string {
	return "/nodes/" + url.PathEscape(r.PathValue("node")) + "/storage"
}

func (m *Module) nodeStorage(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.storageFor(w, r, false); !ok {
		return
	}
	c, _, err := m.Connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	var raw []struct {
		Storage string `json:"storage"`
		Type    string `json:"type"`
		Content string `json:"content"`
		Active  number `json:"active"`
		Enabled number `json:"enabled"`
		Shared  number `json:"shared"`
		Used    number `json:"used"`
		Avail   number `json:"avail"`
		Total   number `json:"total"`
	}
	if err := c.Get(r.Context(), nodeStoragePath(r), &raw); err != nil {
		platform.Error(w, 502, "Could not read the storage: "+err.Error())
		return
	}
	out := []NodeStorage{}
	for _, s := range raw {
		if !storageName.MatchString(s.Storage) {
			continue
		}
		out = append(out, NodeStorage{Storage: s.Storage, Type: clean(s.Type, 40), Content: contentList(s.Content), Active: s.Active > 0, Enabled: s.Enabled > 0,
			Shared: s.Shared > 0, Used: int64(s.Used), Avail: int64(s.Avail), Total: int64(s.Total)})
	}
	slices.SortFunc(out, func(a, b NodeStorage) int { return strings.Compare(a.Storage, b.Storage) })
	platform.JSON(w, 200, out)
}

// contentNeed is a storage that must hold a kind of content.
type contentNeed struct{ Storage, Content string }

// contentLabels are Proxmox's own names for the content kinds, as its
// storage dialog shows them.
var contentLabels = map[string]string{"images": "Disk image", "rootdir": "Container", "vztmpl": "Container template", "iso": "ISO image",
	"backup": "VZDump backup file", "snippets": "Snippets", "import": "Import"}

// contentMissing says, in Proxmox's words, how to let storage on node hold
// a kind of content.
func contentMissing(storage, node, content string) error {
	label := firstNonEmpty(contentLabels[content], content)
	msg := fmt.Sprintf("Storage %s on node %s is not set to hold %s content. In Proxmox: Datacenter, Storage, %s, Edit, Content, tick %s.", storage, node, label, storage, label)
	if content == "import" {
		msg += " Needs Proxmox VE 8.4 or newer."
	}
	return errors.New(msg)
}

// inventoryLacks checks needs against the discovered inventory: a storage
// it knows, with its content listed, that lacks a kind. What it does not
// know is left to the live check.
func inventoryLacks(inv Inventory, node string, needs []contentNeed) error {
	for _, n := range needs {
		for _, s := range inv.Storage {
			if s.Name == n.Storage && (s.Node == node || s.Shared) && s.Content != "" && !slices.Contains(strings.Split(s.Content, ","), n.Content) {
				return contentMissing(n.Storage, node, n.Content)
			}
		}
	}
	return nil
}

// storageLacks reads the node's storages live and refuses, in plain words,
// a storage that is missing on the node or cannot hold the content it is
// needed for. When the list cannot be read, Proxmox's own answer to the
// change decides.
func storageLacks(ctx context.Context, c *Client, node string, needs []contentNeed) error {
	var raw []struct {
		Storage string `json:"storage"`
		Content string `json:"content"`
	}
	if c.Get(ctx, "/nodes/"+url.PathEscape(node)+"/storage", &raw) != nil {
		return nil
	}
	for _, n := range needs {
		i := slices.IndexFunc(raw, func(s struct {
			Storage string `json:"storage"`
			Content string `json:"content"`
		}) bool {
			return s.Storage == n.Storage
		})
		switch {
		case i < 0:
			return fmt.Errorf("Storage %s is not available on node %s", n.Storage, node)
		case !slices.Contains(strings.Split(strings.ReplaceAll(raw[i].Content, " ", ""), ","), n.Content):
			return contentMissing(n.Storage, node, n.Content)
		}
	}
	return nil
}

// contentList keeps the content kinds WeManageIt knows.
func contentList(s string) []string {
	out := []string{}
	for _, k := range strings.Split(s, ",") {
		if k = strings.TrimSpace(k); slices.Contains(contentKinds, k) {
			out = append(out, k)
		}
	}
	return out
}

func (m *Module) storageContent(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.storageFor(w, r, true); !ok {
		return
	}
	c, _, err := m.Connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	var raw []struct {
		VolID     string `json:"volid"`
		Content   string `json:"content"`
		Format    string `json:"format"`
		Size      number `json:"size"`
		CTime     number `json:"ctime"`
		VMID      number `json:"vmid"`
		Notes     string `json:"notes"`
		Protected number `json:"protected"`
	}
	path := nodeStoragePath(r) + "/" + url.PathEscape(r.PathValue("storage")) + "/content"
	if k := r.URL.Query().Get("content"); k != "" {
		if !slices.Contains(contentKinds, k) {
			platform.Error(w, 400, "Unknown content kind")
			return
		}
		path += "?content=" + k
	}
	if err := c.Get(r.Context(), path, &raw); err != nil {
		platform.Error(w, 502, "Could not read the storage's content: "+err.Error())
		return
	}
	out := []ContentItem{}
	for _, v := range raw {
		if !volID.MatchString(v.VolID) || !slices.Contains(contentKinds, v.Content) {
			continue
		}
		it := ContentItem{VolID: v.VolID, Content: v.Content, Format: clean(v.Format, 20), Size: int64(v.Size), VMID: int(v.VMID), Notes: clean(v.Notes, 500),
			Protected: v.Protected > 0, Removable: slices.Contains(removable, v.Content) && v.Protected == 0}
		if v.CTime > 0 {
			t := time.Unix(int64(v.CTime), 0).UTC()
			it.Created = &t
		}
		out = append(out, it)
		if len(out) >= 5000 {
			break
		}
	}
	slices.SortFunc(out, func(a, b ContentItem) int { return strings.Compare(a.VolID, b.VolID) })
	platform.JSON(w, 200, out)
}

// DownloadInput has Proxmox download a file to a storage.
type DownloadInput struct {
	URL               string `json:"url"`
	Content           string `json:"content"`
	Filename          string `json:"filename"`
	Checksum          string `json:"checksum"`
	ChecksumAlgorithm string `json:"checksumAlgorithm"`
}

type downloadJob struct {
	Integration string        `json:"integration"`
	Node        string        `json:"node"`
	Storage     string        `json:"storage"`
	Input       DownloadInput `json:"input"`
}

// checkTransfer checks a download's or upload's content kind, file name
// and checksum.
func checkTransfer(content, file, sum, algorithm string) error {
	switch {
	case !slices.Contains(transferContent, content):
		return errors.New("Download or upload an ISO image, a container template or an import image")
	case !volumeFile.MatchString(file) || strings.Contains(file, ".."):
		return errors.New("Name the file with letters, digits, ., _, + or -")
	case content == "iso" && !strings.HasSuffix(strings.ToLower(file), ".iso") && !strings.HasSuffix(strings.ToLower(file), ".img"):
		return errors.New("An ISO image's name ends in .iso or .img")
	case content == "vztmpl" && !regexp.MustCompile(`\.tar\.(gz|xz|zst)$`).MatchString(file):
		return errors.New("A container template's name ends in .tar.gz, .tar.xz or .tar.zst")
	case content == "import" && !regexp.MustCompile(`\.(qcow2|raw|vmdk|ova|img)$`).MatchString(strings.ToLower(file)):
		return errors.New("An import image's name ends in .qcow2, .raw, .vmdk, .ova or .img")
	case sum != "" && !checksumHex.MatchString(sum):
		return errors.New("Give the checksum as hexadecimal")
	case sum != "" && !slices.Contains([]string{"md5", "sha1", "sha224", "sha256", "sha384", "sha512"}, algorithm):
		return errors.New("Choose the checksum's algorithm")
	}
	return nil
}

func (m *Module) storageDownload(w http.ResponseWriter, r *http.Request) {
	inv, ok := m.storageFor(w, r, true)
	if !ok {
		return
	}
	var in DownloadInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.URL, in.Filename, in.Checksum = strings.TrimSpace(in.URL), strings.TrimSpace(in.Filename), strings.ToLower(strings.TrimSpace(in.Checksum))
	in.ChecksumAlgorithm = firstNonEmpty(in.ChecksumAlgorithm, "sha256")
	u, err := url.Parse(in.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		platform.Error(w, 400, "Give the file's https address")
		return
	}
	if in.Filename == "" {
		in.Filename = u.Path[strings.LastIndex(u.Path, "/")+1:]
	}
	if err := checkTransfer(in.Content, in.Filename, in.Checksum, in.ChecksumAlgorithm); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Checksum == "" {
		platform.Error(w, 400, "Give the file's checksum, as its publisher lists it")
		return
	}
	// Proxmox fetches the file, not Core, and the node resolves the name
	// itself; still, it is never sent to a metadata, loopback or link-local
	// address, the cluster's own addresses, or (unless the provisioning
	// settings allow private sources) a private address.
	ctx, cluster := r.Context(), r.PathValue("id")
	if err := inventoryLacks(inv, r.PathValue("node"), []contentNeed{{r.PathValue("storage"), in.Content}}); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	set, _ := m.provisionSettings(ctx)
	if err := checkDownloadHost(ctx, u.Hostname(), set.PrivateDownloads, m.clusterAddresses(ctx, cluster)); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	node, storage := r.PathValue("node"), r.PathValue("storage")
	u0 := platform.CurrentUser(r)
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, u0, "proxmox.storage.download", "Download "+in.Filename+" to "+storage+" on "+node); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	j, err := m.Jobs.Enqueue(ctx, u0, "proxmox.storage-download", "proxmox-storage:"+cluster+":"+node+":"+storage, "Download "+in.Filename+" to "+storage+" on "+node,
		downloadJob{Integration: cluster, Node: node, Storage: storage, Input: in})
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.storage.download", cluster+"/"+node+"/"+storage, map[bool]string{true: "success", false: "failure"}[err == nil],
		map[string]any{"url": maskURL(in.URL), "file": in.Filename, "content": in.Content}))
	jobs.Accepted(w, j, err)
}

// checkDownloadHost refuses a download from a cloud metadata, loopback or
// link-local address, from one of the cluster's own addresses, and from a
// private address unless allowPrivate. The node resolves the name itself
// when it downloads, so this is a check of what Core resolves now.
func checkDownloadHost(ctx context.Context, host string, allowPrivate bool, own []netip.Addr) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addrs) == 0 {
		return errors.New("Could not resolve " + host)
	}
	for _, a := range addrs {
		a = a.Unmap()
		switch {
		case probe.IsMetadata(a) || probe.IsLocal(a) || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsUnspecified() || a.IsMulticast():
			return errors.New(host + " is not an address Proxmox may download from")
		case slices.Contains(own, a):
			return errors.New(host + " is one of the cluster's own addresses")
		case a.IsPrivate() && !allowPrivate:
			return errors.New(host + " is a private address; allow private download sources in the provisioning settings to use a local mirror")
		}
	}
	return nil
}

// clusterAddresses are the nodes' addresses and the cluster's API host.
func (m *Module) clusterAddresses(ctx context.Context, cluster string) []netip.Addr {
	out := []netip.Addr{}
	var address string
	if m.DB.QueryRow(ctx, `SELECT url FROM proxmox_integrations WHERE id::text=$1`, cluster).Scan(&address) == nil {
		if u, err := url.Parse(address); err == nil {
			if a, err := netip.ParseAddr(u.Hostname()); err == nil {
				out = append(out, a.Unmap())
			}
		}
	}
	if c, _, err := m.Connect(ctx, cluster); err == nil {
		var status []struct {
			Type string `json:"type"`
			IP   string `json:"ip"`
		}
		if c.Get(ctx, "/cluster/status", &status) == nil {
			for _, s := range status {
				if a, err := netip.ParseAddr(s.IP); err == nil && s.Type == "node" {
					out = append(out, a.Unmap())
				}
			}
		}
	}
	return out
}

// maskURL hides a URL's query string and fragment, which may carry a
// token, for audit entries and job output.
func maskURL(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return "(an address)"
	}
	masked := u.Scheme + "://" + u.Host + u.Path
	if u.RawQuery != "" || u.Fragment != "" {
		masked += "?…"
	}
	return masked
}

func (m *Module) runStorageDownload(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var j downloadJob
	if json.Unmarshal(raw, &j) != nil {
		return errors.New("Invalid download")
	}
	note := func(format string, args ...any) { fmt.Fprintln(out, fmt.Sprintf(format, args...)) }
	c, _, err := m.Connect(ctx, j.Integration)
	if err != nil {
		return err
	}
	if err := storageLacks(ctx, c, j.Node, []contentNeed{{j.Storage, j.Input.Content}}); err != nil {
		return err
	}
	form := url.Values{"content": {j.Input.Content}, "filename": {j.Input.Filename}, "url": {j.Input.URL}, "verify-certificates": {"1"}}
	if j.Input.Checksum != "" {
		form.Set("checksum", j.Input.Checksum)
		form.Set("checksum-algorithm", j.Input.ChecksumAlgorithm)
	}
	var upid string
	if err := c.Post(ctx, fmt.Sprintf("/nodes/%s/storage/%s/download-url", url.PathEscape(j.Node), url.PathEscape(j.Storage)), form, &upid); err != nil {
		return errors.New("Proxmox refused the download: " + err.Error())
	}
	note("Downloading %s to %s:%s/%s on %s, checked against its %s checksum.", maskURL(j.Input.URL), j.Storage, j.Input.Content, j.Input.Filename, j.Node, j.Input.ChecksumAlgorithm)
	poll := m.Poll
	if poll == 0 {
		poll = 2 * time.Second
	}
	return m.follow(ctx, c, j.Node, upid, 6*time.Hour, poll, note, out)
}

// maxUpload is the largest file an upload passes through Core.
const maxUpload = 64 << 30

// storageUpload streams the request's body to Proxmox as a file upload:
// Core keeps none of it. content, filename and the optional checksum come
// in the query.
func (m *Module) storageUpload(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.storageFor(w, r, true); !ok {
		return
	}
	q := r.URL.Query()
	content, file := q.Get("content"), strings.TrimSpace(q.Get("filename"))
	sum, algorithm := strings.ToLower(q.Get("checksum")), firstNonEmpty(q.Get("checksumAlgorithm"), "sha256")
	if err := checkTransfer(content, file, sum, algorithm); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if r.ContentLength > maxUpload {
		platform.Error(w, 413, "Upload files of at most 64 GiB; download larger ones from a URL")
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	node, storage := r.PathValue("node"), r.PathValue("storage")
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, platform.CurrentUser(r), "proxmox.storage.upload", "Upload "+file+" to "+storage+" on "+node); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	fields := map[string]string{"content": content}
	if sum != "" {
		fields["checksum"], fields["checksum-algorithm"] = sum, algorithm
	}
	// The server's own timeouts would cut a long upload off; each chunk
	// moves the read and write deadlines on instead, so a stalled upload
	// still ends, and the whole upload ends after uploadLimit.
	uctx, cancel := context.WithTimeout(ctx, uploadLimit)
	defer cancel()
	body := &rollingReader{r: http.MaxBytesReader(w, r.Body, maxUpload), rc: http.NewResponseController(w), idle: uploadIdle}
	body.extend()
	upid, err := c.upload(uctx, fmt.Sprintf("/nodes/%s/storage/%s/upload", url.PathEscape(node), url.PathEscape(storage)), fields, file, body)
	audit := map[string]any{"file": file, "content": content}
	if err != nil {
		audit["error"] = err.Error()
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.storage.upload", cluster+"/"+node+"/"+storage, "failure", audit))
		platform.Error(w, 502, "Proxmox refused the upload: "+err.Error())
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.storage.upload", cluster+"/"+node+"/"+storage, "success", audit))
	platform.JSON(w, 200, map[string]string{"task": upid})
}

// uploadIdle is how long an upload may stall; uploadLimit how long it may
// take in all.
var (
	uploadIdle  = 2 * time.Minute
	uploadLimit = 12 * time.Hour
)

// rollingReader moves the request's read and write deadlines on with each
// chunk it reads.
type rollingReader struct {
	r    io.Reader
	rc   *http.ResponseController
	idle time.Duration
	last time.Time
}

func (b *rollingReader) extend() {
	if now := time.Now(); now.Sub(b.last) > b.idle/8 {
		_ = b.rc.SetReadDeadline(now.Add(b.idle))
		_ = b.rc.SetWriteDeadline(now.Add(b.idle))
		b.last = now
	}
}

func (b *rollingReader) Read(p []byte) (int, error) {
	b.extend()
	return b.r.Read(p)
}

// upload sends a file to Proxmox as multipart form data, streaming it.
// The client has no overall timeout: the request's context bounds it.
func (c *Client) upload(ctx context.Context, p string, fields map[string]string, file string, body io.Reader) (string, error) {
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		err := func() error {
			for k, v := range fields {
				if err := mw.WriteField(k, v); err != nil {
					return err
				}
			}
			part, err := mw.CreateFormFile("filename", file)
			if err != nil {
				return err
			}
			if _, err := io.Copy(part, body); err != nil {
				return err
			}
			return mw.Close()
		}()
		pw.CloseWithError(err)
	}()
	req, err := http.NewRequestWithContext(ctx, "POST", c.base+"/api2/json"+p, pr)
	if err != nil {
		pr.Close()
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", c.token)
	client := &http.Client{Transport: c.http.Transport, CheckRedirect: noRedirect}
	if c.cache != nil {
		// An upload is a change: the next page reads the storage live.
		defer c.cache.Forget(context.WithoutCancel(ctx), perfcache.Proxmox, Scope(c.id))
	}
	res, err := client.Do(req)
	if err != nil {
		pr.Close()
		return "", err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != 200 {
		return "", fmt.Errorf("Proxmox answered %s for %s%s", res.Status, p, pveReason(res, raw))
	}
	var envelope struct{ Data string }
	if json.Unmarshal(raw, &envelope) != nil {
		return "", errors.New("Proxmox answered in a form WeManageIt does not read")
	}
	if envelope.Data != "" && !pveUPID.MatchString(envelope.Data) {
		return "", errors.New("Proxmox answered with an unexpected task")
	}
	return envelope.Data, nil
}

// ContentDelete deletes a volume; confirm is its file name.
type ContentDelete struct {
	VolID   string `json:"volid"`
	Confirm string `json:"confirm"`
}

func (m *Module) storageDelete(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.storageFor(w, r, true); !ok {
		return
	}
	var in ContentDelete
	if !platform.Decode(w, r, &in) {
		return
	}
	storage := r.PathValue("storage")
	if !volID.MatchString(in.VolID) || !strings.HasPrefix(in.VolID, storage+":") {
		platform.Error(w, 400, "Choose a volume on "+storage)
		return
	}
	name := in.VolID[strings.LastIndex(in.VolID, "/")+1:]
	if i := strings.Index(name, ":"); i >= 0 {
		name = name[i+1:]
	}
	if strings.TrimSpace(in.Confirm) != name {
		platform.Error(w, 400, "Type "+name+" to confirm")
		return
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	ctx, cluster, node := r.Context(), r.PathValue("id"), r.PathValue("node")
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	// What the volume is comes from Proxmox, not the request: guest disks
	// and protected backups are refused.
	var info []struct {
		VolID     string `json:"volid"`
		Content   string `json:"content"`
		Protected number `json:"protected"`
	}
	if err := c.Get(ctx, nodeStoragePath(r)+"/"+url.PathEscape(storage)+"/content", &info); err != nil {
		platform.Error(w, 502, "Could not read the storage's content: "+err.Error())
		return
	}
	i := slices.IndexFunc(info, func(v struct {
		VolID     string `json:"volid"`
		Content   string `json:"content"`
		Protected number `json:"protected"`
	}) bool {
		return v.VolID == in.VolID
	})
	switch {
	case i < 0:
		platform.Error(w, 404, in.VolID+" is not on "+storage)
		return
	case !slices.Contains(removable, info[i].Content):
		platform.Error(w, 409, "Guest disks are removed with their guest, not here")
		return
	case info[i].Protected > 0:
		platform.Error(w, 409, in.VolID+" is protected; remove the protection in Proxmox first")
		return
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, platform.CurrentUser(r), "proxmox.storage.delete", "Delete "+in.VolID+" on "+node); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	var upid any
	err = c.Delete(ctx, nodeStoragePath(r)+"/"+url.PathEscape(storage)+"/content/"+url.PathEscape(in.VolID), &upid)
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.storage.delete", cluster+"/"+node+"/"+storage, outcome, map[string]any{"volume": in.VolID, "content": info[i].Content}))
	if err != nil {
		platform.Error(w, 502, "Proxmox refused: "+err.Error())
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// StorageDefinition is one of the cluster's storage definitions. Secrets
// (CIFS and Proxmox Backup Server passwords) are never read back.
type StorageDefinition struct {
	Storage   string   `json:"storage"`
	Type      string   `json:"type"`
	Content   []string `json:"content"`
	Nodes     []string `json:"nodes"`
	Shared    bool     `json:"shared"`
	Disabled  bool     `json:"disabled"`
	Path      string   `json:"path,omitempty"`
	Server    string   `json:"server,omitempty"`
	Export    string   `json:"export,omitempty"`
	Share     string   `json:"share,omitempty"`
	VGName    string   `json:"vgname,omitempty"`
	ThinPool  string   `json:"thinpool,omitempty"`
	Pool      string   `json:"pool,omitempty"`
	Datastore string   `json:"datastore,omitempty"`
	Guests    []int    `json:"guests"`
}

func (m *Module) storageDefinitions(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	out, err := c.storageDefinitions(ctx)
	if err != nil {
		platform.Error(w, 502, "Could not read the storage definitions: "+err.Error())
		return
	}
	inv, _ := m.Inventory(ctx, cluster)
	for i := range out {
		d := &out[i]
		for _, s := range inv.Storage {
			if s.Name == d.Storage {
				for _, g := range s.Guests {
					if !slices.Contains(d.Guests, g) {
						d.Guests = append(d.Guests, g)
					}
				}
			}
		}
		slices.Sort(d.Guests)
	}
	platform.JSON(w, 200, out)
}

// storageDefinitions reads the cluster's storage definitions, without the
// guests on each.
func (c *Client) storageDefinitions(ctx context.Context) ([]StorageDefinition, error) {
	var raw []map[string]any
	if err := c.Get(ctx, "/storage", &raw); err != nil {
		return nil, err
	}
	str := func(v map[string]any, k string) string { s, _ := v[k].(string); return clean(s, 255) }
	out := []StorageDefinition{}
	for _, v := range raw {
		d := StorageDefinition{Storage: str(v, "storage"), Type: str(v, "type"), Content: contentList(str(v, "content")), Nodes: []string{},
			Shared: fmt.Sprint(v["shared"]) == "1", Disabled: fmt.Sprint(v["disable"]) == "1", Path: str(v, "path"), Server: str(v, "server"), Export: str(v, "export"),
			Share: str(v, "share"), VGName: str(v, "vgname"), ThinPool: str(v, "thinpool"), Pool: str(v, "pool"), Datastore: str(v, "datastore"), Guests: []int{}}
		if !storageName.MatchString(d.Storage) {
			continue
		}
		for _, n := range strings.Split(str(v, "nodes"), ",") {
			if n = strings.TrimSpace(n); nodeName.MatchString(n) {
				d.Nodes = append(d.Nodes, n)
			}
		}
		out = append(out, d)
	}
	return out, nil
}

// StorageInput adds a storage definition. Password goes to Proxmox only.
type StorageInput struct {
	Storage     string   `json:"storage"`
	Type        string   `json:"type"`
	Content     []string `json:"content"`
	Nodes       []string `json:"nodes"`
	Path        string   `json:"path"`
	Server      string   `json:"server"`
	Export      string   `json:"export"`
	Share       string   `json:"share"`
	Domain      string   `json:"domain"`
	Username    string   `json:"username"`
	Password    string   `json:"password"`
	VGName      string   `json:"vgname"`
	ThinPool    string   `json:"thinpool"`
	Pool        string   `json:"pool"`
	Datastore   string   `json:"datastore"`
	Namespace   string   `json:"namespace"`
	Fingerprint string   `json:"fingerprint"`
}

var (
	hostOrAddress = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.:-]{0,252})$`)
	absPath       = regexp.MustCompile(`^/[A-Za-z0-9_./-]{0,250}$`)
	plainName     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@/-]{0,100}$`)
	pbsStoreUser  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}@[A-Za-z0-9_.-]{1,64}(![A-Za-z0-9_.-]{1,64})?$`)
	fingerprintRe = regexp.MustCompile(`^([0-9A-Fa-f]{2}:){31}[0-9A-Fa-f]{2}$`)
)

// systemDirs hold the node's own system; a directory storage there could
// fill or overwrite it.
var systemDirs = []string{"/bin", "/boot", "/dev", "/etc", "/lib", "/lib32", "/lib64", "/proc", "/root", "/run", "/sbin", "/sys", "/usr", "/var/log", "/var/lib/dpkg", "/var/lib/pve-cluster"}

// systemPath says a path is / itself, a top directory of the system
// (/var, /home, /tmp and the like) or inside a system directory.
func systemPath(p string) bool {
	p = strings.TrimRight(p, "/")
	if p == "" || slices.Contains([]string{"/var", "/var/lib", "/home", "/tmp", "/opt", "/srv", "/mnt", "/media"}, p) {
		return true
	}
	for _, d := range systemDirs {
		if p == d || strings.HasPrefix(p, d+"/") {
			return true
		}
	}
	return false
}

// storageForm checks a storage definition and builds Proxmox's form.
func storageForm(in StorageInput) (url.Values, error) {
	f := url.Values{"storage": {in.Storage}, "type": {in.Type}}
	switch {
	case !storageName.MatchString(in.Storage):
		return nil, errors.New("Name the storage with letters, digits, ., _ or -, starting with a letter")
	case !slices.Contains(storageTypes, in.Type):
		return nil, errors.New("Choose directory, NFS, CIFS, LVM-thin, ZFS or Proxmox Backup Server")
	}
	for _, k := range in.Content {
		if !slices.Contains(contentKinds, k) {
			return nil, errors.New("Unknown content kind " + k)
		}
	}
	if len(in.Content) > 0 && in.Type != "pbs" {
		f.Set("content", strings.Join(in.Content, ","))
	}
	for _, n := range in.Nodes {
		if !nodeName.MatchString(n) {
			return nil, errors.New("Choose the nodes from the cluster")
		}
	}
	if len(in.Nodes) > 0 {
		f.Set("nodes", strings.Join(in.Nodes, ","))
	}
	need := func(ok bool, msg string) error {
		if !ok {
			return errors.New(msg)
		}
		return nil
	}
	var err error
	switch in.Type {
	case "dir":
		err = need(absPath.MatchString(in.Path) && !strings.Contains(in.Path, ".."), "Give the directory's absolute path")
		if err == nil && systemPath(in.Path) {
			err = errors.New(in.Path + " is a system directory; give a directory for storage, such as /srv/backups or /mnt/data")
		}
		f.Set("path", in.Path)
	case "nfs":
		err = need(hostOrAddress.MatchString(in.Server) && absPath.MatchString(in.Export), "Give the NFS server and its export path")
		f.Set("server", in.Server)
		f.Set("export", in.Export)
	case "cifs":
		err = need(hostOrAddress.MatchString(in.Server) && plainName.MatchString(in.Share) && (in.Username == "" || plainName.MatchString(in.Username)) &&
			(in.Domain == "" || plainName.MatchString(in.Domain)), "Give the CIFS server, share and, if needed, user and domain")
		f.Set("server", in.Server)
		f.Set("share", in.Share)
		if in.Username != "" {
			f.Set("username", in.Username)
			f.Set("password", in.Password)
		}
		if in.Domain != "" {
			f.Set("domain", in.Domain)
		}
	case "lvmthin":
		err = need(plainName.MatchString(in.VGName) && plainName.MatchString(in.ThinPool), "Give the volume group and thin pool")
		f.Set("vgname", in.VGName)
		f.Set("thinpool", in.ThinPool)
	case "zfspool":
		err = need(plainName.MatchString(in.Pool), "Give the ZFS pool or dataset")
		f.Set("pool", in.Pool)
	case "pbs":
		err = need(hostOrAddress.MatchString(in.Server) && plainName.MatchString(in.Datastore) && pbsStoreUser.MatchString(in.Username) && in.Password != "" &&
			(in.Fingerprint == "" || fingerprintRe.MatchString(in.Fingerprint)) && (in.Namespace == "" || plainName.MatchString(in.Namespace)),
			"Give the backup server, datastore, user (user@realm!token or user@realm), its password or token secret and the certificate fingerprint")
		f.Set("server", in.Server)
		f.Set("datastore", in.Datastore)
		f.Set("username", in.Username)
		f.Set("password", in.Password)
		if in.Fingerprint != "" {
			f.Set("fingerprint", in.Fingerprint)
		}
		if in.Namespace != "" {
			f.Set("namespace", in.Namespace)
		}
	}
	if err == nil && strings.ContainsAny(in.Password, "\r\n\x00") {
		err = errors.New("A password cannot contain line breaks")
	}
	return f, err
}

func (m *Module) addStorage(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in StorageInput
	if !platform.Decode(w, r, &in) {
		return
	}
	form, err := storageForm(in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, platform.CurrentUser(r), "proxmox.storage.add", "Add storage "+in.Storage); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	err = c.Post(ctx, "/storage", form, nil)
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.storage.add", cluster+"/"+in.Storage, outcome, map[string]any{"type": in.Type, "content": in.Content, "nodes": in.Nodes}))
	if err != nil {
		platform.Error(w, 502, "Proxmox refused the storage: "+err.Error())
		return
	}
	m.repoll(cluster)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// RemoveStorage removes a definition; confirm is its name. The data on it
// stays where it is.
type RemoveStorage struct {
	Confirm string `json:"confirm"`
}

func (m *Module) removeStorage(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RemoveStorage
	if !platform.Decode(w, r, &in) {
		return
	}
	storage := r.PathValue("storage")
	if !storageName.MatchString(storage) || strings.TrimSpace(in.Confirm) != storage {
		platform.Error(w, 400, "Type "+storage+" to confirm")
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	inv, err := m.Inventory(ctx, cluster)
	if err != nil {
		platform.Error(w, 409, "Discover the cluster first")
		return
	}
	// Which guests use the storage comes from a fresh read of its content on
	// every node, not from the last discovery.
	users, err := m.storageUsers(ctx, cluster, inv, storage)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if len(users) > 0 {
		platform.Error(w, 409, storage+" holds disks of guests "+strings.Join(users, ", ")+"; move them first")
		return
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, platform.CurrentUser(r), "proxmox.storage.remove", "Remove storage "+storage); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	err = c.Delete(ctx, "/storage/"+url.PathEscape(storage), nil)
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.storage.remove", cluster+"/"+storage, outcome, nil))
	if err != nil {
		platform.Error(w, 502, "Proxmox refused: "+err.Error())
		return
	}
	m.repoll(cluster)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// storageUsers reads which guests have volumes on a storage, from each
// online node's view of its content now.
func (m *Module) storageUsers(ctx context.Context, cluster string, inv Inventory, storage string) ([]string, error) {
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		return nil, err
	}
	users, read := []string{}, 0
	for _, n := range inv.Nodes {
		if n.Status != "online" || !nodeName.MatchString(n.Name) {
			continue
		}
		var on []struct {
			Storage string `json:"storage"`
		}
		if c.Get(ctx, "/nodes/"+url.PathEscape(n.Name)+"/storage", &on) != nil {
			continue
		}
		if !slices.ContainsFunc(on, func(s struct {
			Storage string `json:"storage"`
		}) bool {
			return s.Storage == storage
		}) {
			read++
			continue
		}
		var content []struct {
			VMID number `json:"vmid"`
		}
		if err := c.Get(ctx, "/nodes/"+url.PathEscape(n.Name)+"/storage/"+url.PathEscape(storage)+"/content", &content); err != nil {
			return nil, errors.New("Could not read " + storage + " on " + n.Name + " to check no guest uses it; try again when it is reachable")
		}
		read++
		for _, v := range content {
			if id := strconv.Itoa(int(v.VMID)); v.VMID > 0 && !slices.Contains(users, id) {
				users = append(users, id)
			}
		}
	}
	if read == 0 {
		return nil, errors.New("No node could be read to check no guest uses " + storage)
	}
	slices.Sort(users)
	return users, nil
}

// repoll reads the cluster again in the background after a change.
func (m *Module) repoll(cluster string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_, _ = m.PollCluster(ctx, cluster, false)
	}()
}
