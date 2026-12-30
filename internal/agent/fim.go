package agent

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/redact"
)

// fimScan answers a FIMScanTask: read-only, no command, bounded in files,
// bytes hashed, CPU share and time (internal/agentprotocol/fim.go).
func (c *Client) fimScan(ctx context.Context, task agentprotocol.Task) agentprotocol.FIMScan {
	var in agentprotocol.FIMScanRequest
	fail := func(state, msg string) agentprotocol.FIMScan {
		return agentprotocol.FIMScan{State: state, Message: msg, Entries: []agentprotocol.FIMEntry{}, Sensors: []agentprotocol.FIMSensor{},
			Refused: []agentprotocol.FIMRefused{}, CheckedAt: time.Now().UTC()}
	}
	if len(task.Body) > 64<<10 || json.Unmarshal(task.Body, &in) != nil || len(in.Paths) > agentprotocol.FIMMaxPaths || len(in.Exclude) > agentprotocol.FIMMaxExcludes {
		return fail(agentprotocol.FirewallError, "Invalid request")
	}
	for _, p := range in.Paths {
		if !agentprotocol.ValidFIMPath(p) {
			return fail(agentprotocol.FirewallError, "Invalid path "+p)
		}
	}
	for _, e := range in.Exclude {
		if !agentprotocol.ValidFIMExclude(e) {
			return fail(agentprotocol.FirewallError, "Invalid exclusion "+e)
		}
	}
	if c.config.HostRoot == "" {
		return fail(agentprotocol.FirewallUnavailable, "Start the agent with -host-root to watch the host's files")
	}
	in.Clamp()
	ctx, cancel := context.WithTimeout(ctx, agentprotocol.FIMMaxSeconds*time.Second)
	defer cancel()
	s := newFIMScanner(c.config.HostRoot, in)
	res := s.scan(ctx)
	if in.Sensors {
		res.Sensors = c.fimSensors(ctx)
	}
	res.PackageDigest, res.PackageChangedAt = packageState(c.config.HostRoot)
	res.TookMillis = time.Since(s.start).Milliseconds()
	return res
}

// fimFS reads host paths below the host root. On Linux no path component
// is followed through a symlink (fim_linux.go).
type fimFS interface {
	Lstat(host string) (os.FileInfo, error)
	Readlink(host string) (string, error)
	OpenDir(host string) (*os.File, error)
	// Open opens a regular file for reading, never blocking on a FIFO.
	Open(host string) (*os.File, error)
}

// fimScanner walks the host's files below root (the host's / on disk).
type fimScanner struct {
	root  string
	req   agentprotocol.FIMScanRequest
	fs    fimFS
	now   func() time.Time
	sleep func(time.Duration)
	start time.Time
	busy  time.Duration
	seen  map[string]bool
	dirs  map[[2]uint64]bool
	res   agentprotocol.FIMScan
	// pending counts directory entries queued, for the files cap.
	pending int
	// textBytes counts the text sent.
	textBytes int
}

func newFIMScanner(root string, req agentprotocol.FIMScanRequest) *fimScanner {
	req.Clamp()
	return &fimScanner{root: root, req: req, fs: newFIMFS(root), now: time.Now, sleep: time.Sleep, start: time.Now(), seen: map[string]bool{},
		dirs: map[[2]uint64]bool{},
		res: agentprotocol.FIMScan{State: agentprotocol.FirewallOK, Entries: []agentprotocol.FIMEntry{}, Sensors: []agentprotocol.FIMSensor{},
			Refused: []agentprotocol.FIMRefused{}, Complete: true}}
}

// readlink reports whether a host path is a symlink and its target.
func (s *fimScanner) readlink(host string) (string, bool, error) {
	fi, err := s.fs.Lstat(host)
	if err != nil {
		return "", false, err
	}
	if fi.Mode()&fs.ModeSymlink == 0 {
		return "", false, nil
	}
	t, err := s.fs.Readlink(host)
	return t, true, err
}

// fimDir is what a scan knows of a directory whose entries it reads.
// Trusted directories can only be written by root: root-owned, not group-
// or world-writable, below a trusted one. In any other directory, a file
// another user owns and that has more hard links may be a link a user made
// to a file they cannot read, so it is not hashed; and nothing on another
// file system (a FUSE mount a user made, which can block) is read.
type fimDir struct {
	uid     int
	dev     uint64
	trusted bool
}

func fimDirOf(fi os.FileInfo, parentTrusted bool) fimDir {
	uid, _, _ := fimOwner(fi)
	dev, _, _ := fimInode(fi)
	return fimDir{uid: uid, dev: dev, trusted: parentTrusted && uid == 0 && fi.Mode().Perm()&0o022 == 0}
}

// foreign reports whether an entry of a directory must not be read: on
// another file system or a hard link of another user's file, in a
// directory a user other than root can write.
func (d fimDir) foreign(fi os.FileInfo) bool {
	if d.trusted {
		return false
	}
	uid, _, _ := fimOwner(fi)
	dev, _, nlink := fimInode(fi)
	return dev != d.dev || (uid != d.uid && nlink > 1 && !fi.IsDir())
}

// rootDir is the directory holding a watched path, trusted when every
// directory from / to it is.
func (s *fimScanner) rootDir(p string) (fimDir, bool) {
	d := fimDir{trusted: true}
	cur := "/"
	segs := strings.Split(strings.Trim(path.Dir(p), "/"), "/")
	for i := -1; i < len(segs); i++ {
		if i >= 0 {
			if segs[i] == "" {
				continue
			}
			cur = path.Join(cur, segs[i])
		}
		fi, err := s.fs.Lstat(cur)
		if err != nil || !fi.IsDir() {
			return fimDir{}, false
		}
		d = fimDirOf(fi, d.trusted)
	}
	return d, true
}

// fimResolve resolves a host path's symlinks as the host would see them:
// an absolute target starts again at the host's /, a relative one at the
// link's directory, and ".." never climbs above /. The result is the
// path's real place, which is what the allow- and deny-lists are checked
// against.
func fimResolve(p string, readlink func(host string) (string, bool, error)) (string, error) {
	rest := strings.Split(strings.Trim(p, "/"), "/")
	cur, hops := "/", 0
	for len(rest) > 0 {
		seg := rest[0]
		rest = rest[1:]
		switch seg {
		case "", ".":
			continue
		case "..":
			cur = path.Dir(cur)
			continue
		}
		next := path.Join(cur, seg)
		target, link, err := readlink(next)
		if err != nil {
			return "", err
		}
		if !link {
			cur = next
			continue
		}
		if hops++; hops > 40 || len(target) > 4096 {
			return "", errors.New("too many symlinks")
		}
		if strings.HasPrefix(target, "/") {
			cur = "/"
		}
		rest = append(strings.Split(strings.Trim(target, "/"), "/"), rest...)
	}
	return cur, nil
}

// expand turns a watched path into the host paths it names: "*" segments
// become each directory there (at most 1,000).
func (s *fimScanner) expand(p string) []string {
	out := []string{"/"}
	for _, seg := range strings.Split(strings.Trim(p, "/"), "/") {
		var next []string
		for _, base := range out {
			if seg != "*" {
				next = append(next, path.Join(base, seg))
				continue
			}
			real, err := fimResolve(base, s.readlink)
			if err != nil {
				continue
			}
			d, err := s.fs.OpenDir(real)
			if err != nil {
				continue
			}
			ents, _ := d.ReadDir(1000)
			d.Close()
			names := make([]string, 0, len(ents))
			for _, e := range ents {
				names = append(names, e.Name())
			}
			slices.Sort(names)
			for _, n := range names {
				next = append(next, path.Join(base, n))
			}
		}
		out = next
	}
	return out
}

func (s *fimScanner) refuse(p, why string) {
	s.res.Refused = append(s.res.Refused, agentprotocol.FIMRefused{Path: p, Reason: why})
}

// scan reads every watched path.
func (s *fimScanner) scan(ctx context.Context) agentprotocol.FIMScan {
	for _, p := range s.req.Paths {
		wild := strings.Contains(p, "*")
		for _, host := range s.expand(p) {
			real, err := fimResolve(host, s.readlink)
			if err != nil {
				if !wild {
					s.refuse(host, "Not on this Server")
				}
				continue
			}
			if !agentprotocol.FIMAllowed(real) {
				s.refuse(host, "Leads to "+real+", outside the allowed paths")
				continue
			}
			if !s.walk(ctx, real) {
				s.res.Complete = false
				s.res.CheckedAt = time.Now().UTC()
				return s.res
			}
		}
	}
	s.res.CheckedAt = time.Now().UTC()
	return s.res
}

// walk reads a tree without following symlinks; it returns false when a
// cap stopped it.
func (s *fimScanner) walk(ctx context.Context, root string) bool {
	top, ok := s.rootDir(root)
	if !ok {
		return true
	}
	type item struct {
		path string
		dir  fimDir
	}
	stack := []item{{root, top}}
	s.pending++
	for len(stack) > 0 {
		if ctx.Err() != nil {
			s.res.Stopped = "time"
			return false
		}
		it := stack[len(stack)-1]
		p := it.path
		stack = stack[:len(stack)-1]
		s.pending--
		if s.seen[p] {
			continue
		}
		s.seen[p] = true
		t := s.now()
		if p != root && agentprotocol.FIMExcluded(p, s.req.Exclude) {
			s.throttle(s.now().Sub(t))
			continue
		}
		if len(s.res.Entries) >= s.req.MaxFiles {
			s.res.Stopped = "files"
			return false
		}
		fi, err := s.fs.Lstat(p)
		if err != nil {
			continue
		}
		foreign := it.dir.foreign(fi)
		uid, gid, ctime := fimOwner(fi)
		e := agentprotocol.FIMEntry{Path: p, Mode: uint32(fi.Mode().Perm()) | modeBits(fi.Mode()), UID: uid, GID: gid, MTime: fi.ModTime().Unix(), CTime: ctime}
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			e.Kind = agentprotocol.FIMLink
			if t, err := s.fs.Readlink(p); err == nil && len(t) <= 4096 {
				e.Target = t
			}
		case fi.IsDir():
			e.Kind = agentprotocol.FIMDir
			dev, ino, _ := fimInode(fi)
			if foreign || (ino != 0 && s.dirs[[2]uint64{dev, ino}]) {
				// Another file system in a user's directory, or a directory
				// already read (a bind mount): listed, not entered.
				break
			}
			s.dirs[[2]uint64{dev, ino}] = true
			names, ok := s.names(p, fi)
			if !ok {
				s.res.Stopped = "files"
				return false
			}
			d := fimDirOf(fi, it.dir.trusted)
			for i := len(names) - 1; i >= 0; i-- {
				stack = append(stack, item{path.Join(p, names[i]), d})
			}
			s.pending += len(names)
		case fi.Mode().IsRegular():
			e.Kind, e.Size = agentprotocol.FIMFile, fi.Size()
			s.throttle(s.now().Sub(t))
			if foreign {
				e.Skipped = agentprotocol.FIMSkipSecret
				break
			}
			e.SHA256, e.Skipped = s.hash(ctx, p, fi)
		default:
			// Devices, sockets and FIFOs: never opened.
			e.Kind = agentprotocol.FIMOther
		}
		if e.Kind != agentprotocol.FIMFile {
			// Listing and matching exclusions count towards the CPU share too.
			s.throttle(s.now().Sub(t))
		}
		s.res.Entries = append(s.res.Entries, e)
	}
	return true
}

// modeBits keeps setuid, setgid and sticky in Unix positions.
func modeBits(m fs.FileMode) uint32 {
	var b uint32
	if m&fs.ModeSetuid != 0 {
		b |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		b |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		b |= 0o1000
	}
	return b
}

// names lists a directory, sorted, in chunks so a huge directory cannot
// exhaust memory; ok is false when the files cap would be passed.
func (s *fimScanner) names(dir string, listed os.FileInfo) ([]string, bool) {
	f, err := s.fs.OpenDir(dir)
	if err != nil {
		return nil, true
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !os.SameFile(st, listed) {
		// Swapped since it was listed: not read.
		return nil, true
	}
	var out []string
	for {
		ents, err := f.ReadDir(1000)
		for _, e := range ents {
			out = append(out, e.Name())
		}
		if len(s.res.Entries)+s.pending+len(out) > s.req.MaxFiles*2 {
			return nil, false
		}
		if err != nil || len(ents) == 0 {
			break
		}
	}
	slices.Sort(out)
	return out, true
}

// hash is a file's SHA-256, unless it may hold secrets (never opened), is
// too large or the scan's bytes are spent. It reads the file it listed:
// one swapped for another or for a symlink is not read.
func (s *fimScanner) hash(ctx context.Context, p string, listed os.FileInfo) (string, string) {
	switch {
	case agentprotocol.FIMSecret(p):
		return "", agentprotocol.FIMSkipSecret
	case listed.Size() > int64(s.req.MaxFileMB)<<20:
		return "", agentprotocol.FIMSkipLarge
	case s.res.HashedBytes+listed.Size() > int64(s.req.MaxMB)<<20:
		return "", agentprotocol.FIMSkipBudget
	}
	f, err := s.fs.Open(p)
	if err != nil {
		return "", agentprotocol.FIMSkipUnreadable
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(st, listed) {
		return "", agentprotocol.FIMSkipUnreadable
	}
	h := sha256.New()
	var text []byte
	keep := s.req.Texts && listed.Size() <= agentprotocol.FIMMaxTextBytes && len(s.res.Texts) < agentprotocol.FIMMaxTexts && agentprotocol.FIMTextPath(p)
	buf := make([]byte, 256<<10)
	// A file that grows while it is read stops at the per-file and per-scan
	// caps, and has no hash.
	limit := min(int64(s.req.MaxFileMB)<<20, int64(s.req.MaxMB)<<20-s.res.HashedBytes)
	r := io.LimitReader(f, limit)
	var read int64
	for {
		if ctx.Err() != nil {
			return "", agentprotocol.FIMSkipBudget
		}
		t := s.now()
		n, err := r.Read(buf)
		h.Write(buf[:n])
		if keep {
			text = append(text, buf[:n]...)
			keep = len(text) <= agentprotocol.FIMMaxTextBytes
		}
		read += int64(n)
		s.res.HashedBytes += int64(n)
		s.throttle(s.now().Sub(t))
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", agentprotocol.FIMSkipUnreadable
		}
	}
	if read == limit {
		if n, _ := f.Read(buf[:1]); n > 0 {
			return "", agentprotocol.FIMSkipLarge
		}
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if keep && utf8.Valid(text) && bytes.IndexByte(text, 0) < 0 {
		t := s.now()
		// Masked here, so that no secret leaves the Server.
		masked := redact.Config(string(text))
		if s.textBytes+len(masked) <= agentprotocol.FIMMaxTextsMB<<20 {
			s.textBytes += len(masked)
			s.res.Texts = append(s.res.Texts, agentprotocol.FIMText{Path: p, SHA256: sum, Text: masked})
		}
		s.throttle(s.now().Sub(t))
	}
	return sum, ""
}

// throttle pauses so the scan's reading and hashing use at most its CPU
// share of one processor.
func (s *fimScanner) throttle(d time.Duration) {
	s.busy += d
	share := float64(s.req.CPUPercent) / 100
	want := time.Duration(float64(s.busy) / share)
	if el := s.now().Sub(s.start); want > el {
		s.sleep(min(want-el, 2*time.Second))
	}
}

// packageState identifies the package database's state by its size and
// time (it is not read) and says when it last changed.
func packageState(root string) (string, time.Time) {
	for _, f := range []string{"var/lib/dpkg/status", "var/lib/rpm/rpmdb.sqlite", "var/lib/rpm/Packages", "lib/apk/db/installed"} {
		if fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(f))); err == nil && fi.Mode().IsRegular() {
			sum := sha256.Sum256(fmt.Appendf(nil, "%s|%d|%d", f, fi.Size(), fi.ModTime().UnixNano()))
			return hex.EncodeToString(sum[:8]), fi.ModTime().UTC()
		}
	}
	return "", time.Time{}
}

var containerID = regexp.MustCompile(`^[a-f0-9]{12,64}$`)

// fimSensors reads the host's users, groups, loaded kernel modules and
// containers with host access.
func (c *Client) fimSensors(ctx context.Context) []agentprotocol.FIMSensor {
	out := []agentprotocol.FIMSensor{}
	add := func(kind, name, detail string) {
		if len(out) < agentprotocol.FIMMaxSensors && name != "" {
			out = append(out, agentprotocol.FIMSensor{Kind: kind, Name: name, Detail: detail})
		}
	}
	passwd, _ := c.hostFile("etc/passwd", 4<<20)
	for _, u := range parsePasswd(passwd) {
		add(agentprotocol.SensorUser, u.Name, u.Detail)
	}
	group, _ := c.hostFile("etc/group", 4<<20)
	for _, g := range parseGroup(group) {
		add(agentprotocol.SensorGroup, g.Name, g.Detail)
	}
	for _, p := range []string{filepath.Join(c.procRoot, "proc", "modules"), filepath.Join(c.config.HostRoot, "proc", "modules")} {
		if f, err := os.Open(p); err == nil {
			for _, name := range parseModules(io.LimitReader(f, 1<<20)) {
				add(agentprotocol.SensorModule, name, "")
			}
			f.Close()
			break
		}
	}
	if c.docker != nil {
		for _, ct := range c.hostAccessContainers(ctx) {
			add(agentprotocol.SensorContainer, ct.Name, ct.Detail)
		}
	}
	return out
}

// parsePasswd reads /etc/passwd: name, ids, home and shell. The password
// field is never read.
func parsePasswd(s string) []agentprotocol.FIMSensor {
	var out []agentprotocol.FIMSensor
	sc := bufio.NewScanner(strings.NewReader(s))
	for sc.Scan() {
		f := strings.Split(sc.Text(), ":")
		if len(f) < 7 || strings.HasPrefix(f[0], "#") || len(f[0]) > 64 {
			continue
		}
		out = append(out, agentprotocol.FIMSensor{Kind: agentprotocol.SensorUser, Name: f[0], Detail: fmt.Sprintf("uid=%s gid=%s home=%s shell=%s", f[2], f[3], f[5], f[6])})
	}
	return out
}

// parseGroup reads /etc/group: name, id and members. The password field is
// never read.
func parseGroup(s string) []agentprotocol.FIMSensor {
	var out []agentprotocol.FIMSensor
	sc := bufio.NewScanner(strings.NewReader(s))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		f := strings.Split(sc.Text(), ":")
		if len(f) < 4 || strings.HasPrefix(f[0], "#") || len(f[0]) > 64 {
			continue
		}
		members := strings.Split(f[3], ",")
		slices.Sort(members)
		out = append(out, agentprotocol.FIMSensor{Kind: agentprotocol.SensorGroup, Name: f[0], Detail: "gid=" + f[2] + " members=" + strings.Trim(strings.Join(members, ","), ",")})
	}
	return out
}

// parseModules reads /proc/modules' module names.
func parseModules(r io.Reader) []string {
	var out []string
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) > 0 && len(f[0]) <= 64 {
			out = append(out, f[0])
		}
	}
	return out
}

// sensitiveMounts are host paths a container should not see.
var sensitiveMounts = []string{"/", "/etc", "/root", "/proc", "/sys", "/boot", "/dev", "/var/run/docker.sock", "/run/docker.sock", "/var/lib/docker", "/run/containerd/containerd.sock"}

type hostAccess struct{ Name, Detail string }

// hostAccessContainers lists running containers with host access: what
// makes escaping them easier, never their environment or contents.
func (c *Client) hostAccessContainers(ctx context.Context) []hostAccess {
	var list []struct{ ID string }
	if err := c.dockerJSON(ctx, "GET", "/containers/json", nil, &list); err != nil {
		return nil
	}
	var out []hostAccess
	for i, ct := range list {
		if i == agentprotocol.FIMMaxContainers || ctx.Err() != nil {
			break
		}
		if !containerID.MatchString(ct.ID) {
			continue
		}
		var in struct {
			Name       string
			Config     struct{ Image string }
			HostConfig struct {
				Privileged                    bool
				PidMode, NetworkMode, IpcMode string
				CapAdd                        []string
			}
			Mounts []struct{ Source string }
		}
		if c.dockerJSON(ctx, "GET", "/containers/"+ct.ID+"/json", nil, &in) != nil {
			continue
		}
		var why []string
		if in.HostConfig.Privileged {
			why = append(why, "privileged")
		}
		for _, ns := range []struct{ name, mode string }{{"pid", in.HostConfig.PidMode}, {"network", in.HostConfig.NetworkMode}, {"ipc", in.HostConfig.IpcMode}} {
			if ns.mode == "host" {
				why = append(why, "host "+ns.name)
			}
		}
		for _, capName := range in.HostConfig.CapAdd {
			switch strings.ToUpper(strings.TrimPrefix(strings.ToUpper(capName), "CAP_")) {
			case "ALL", "SYS_ADMIN", "SYS_MODULE", "SYS_PTRACE", "DAC_READ_SEARCH":
				why = append(why, "cap "+strings.ToUpper(capName))
			}
		}
		for _, mt := range in.Mounts {
			if slices.Contains(sensitiveMounts, path.Clean(mt.Source)) {
				why = append(why, "mounts "+path.Clean(mt.Source))
			}
		}
		if len(why) == 0 {
			continue
		}
		slices.Sort(why)
		out = append(out, hostAccess{Name: strings.TrimPrefix(in.Name, "/"), Detail: strings.Join(slices.Compact(why), ", ") + " image=" + in.Config.Image})
	}
	return out
}
