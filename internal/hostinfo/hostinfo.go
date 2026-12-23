// Package hostinfo reads host hardware and files for the agent's opt-in host
// management. Every path is confined to a configured host root; reads are
// here, changes (written only through a separate switch) in change.go.
package hostinfo

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	MaxEntries   = 5000
	MaxFileBytes = 8 << 20
	maxDevices   = 1024
)

// Error carries an HTTP-style status for problems caused by the request or the
// host's configuration rather than by the agent itself.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

type PCIDevice struct {
	Address    string `json:"address"`
	Class      string `json:"class"`
	ClassName  string `json:"className"`
	VendorID   string `json:"vendorId"`
	DeviceID   string `json:"deviceId"`
	VendorName string `json:"vendorName"`
	DeviceName string `json:"deviceName"`
	Driver     string `json:"driver"`
}
type Partition struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"sizeBytes"`
}
type Disk struct {
	Name       string      `json:"name"`
	Path       string      `json:"path"`
	SizeBytes  int64       `json:"sizeBytes"`
	Model      string      `json:"model"`
	Vendor     string      `json:"vendor"`
	Serial     string      `json:"serial"`
	Transport  string      `json:"transport"`
	Rotational bool        `json:"rotational"`
	Removable  bool        `json:"removable"`
	Partitions []Partition `json:"partitions"`
}
type Entry struct {
	Name     string    `json:"name"`
	Type     string    `json:"type"`
	Size     int64     `json:"size"`
	Mode     string    `json:"mode"`
	Modified time.Time `json:"modified"`
	Target   string    `json:"target,omitempty"`
}
type Listing struct {
	Path      string  `json:"path"`
	Entries   []Entry `json:"entries"`
	Truncated bool    `json:"truncated"`
}
type File struct {
	Path     string    `json:"path"`
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	// SHA256 (hex) is sent back as Change.Expect when an edit is saved.
	SHA256  string `json:"sha256"`
	Content []byte `json:"content"`
}

// CleanPath accepts an absolute slash path and returns its canonical form.
func CleanPath(p string) (string, error) {
	if p == "" {
		p = "/"
	}
	if !strings.HasPrefix(p, "/") || len(p) > 4096 || strings.ContainsAny(p, "\x00\\") {
		return "", &Error{400, "Use an absolute host path"}
	}
	return path.Clean(p), nil
}

// Handle runs one host operation against root and returns a JSON-encodable result.
func Handle(root, action, p string) (any, error) {
	switch action {
	case "devices":
		return PCIDevices(root)
	case "disks":
		return Disks(root)
	case "status":
		return HostStatus(root, time.Now())
	case "identity":
		return MachineIdentity(root), nil
	case "list":
		return List(root, p)
	case "read":
		return Read(root, p)
	case FolderList:
		return ListFolder(root, p)
	case FolderRead:
		return ReadFolderFile(root, p)
	default:
		return nil, &Error{400, "Unknown host operation"}
	}
}

func read(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

var pciClasses = map[string]string{
	"00": "Unclassified device", "01": "Mass storage controller", "02": "Network controller", "03": "Display controller",
	"04": "Multimedia controller", "05": "Memory controller", "06": "Bridge", "07": "Communication controller",
	"08": "Generic system peripheral", "09": "Input device controller", "0a": "Docking station", "0b": "Processor",
	"0c": "Serial bus controller", "0d": "Wireless controller", "0e": "Intelligent controller", "0f": "Satellite communications controller",
	"10": "Encryption controller", "11": "Signal processing controller", "12": "Processing accelerator", "13": "Non-essential instrumentation",
	"40": "Coprocessor", "ff": "Unassigned class",
}

func PCIDevices(root string) ([]PCIDevice, error) {
	base := filepath.Join(root, "sys", "bus", "pci", "devices")
	entries, err := os.ReadDir(base)
	if errors.Is(err, fs.ErrNotExist) {
		return []PCIDevice{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []PCIDevice{}
	for _, e := range entries {
		if len(out) >= maxDevices {
			break
		}
		dir := filepath.Join(base, e.Name())
		d := PCIDevice{Address: e.Name(), VendorID: hexID(read(filepath.Join(dir, "vendor"))), DeviceID: hexID(read(filepath.Join(dir, "device")))}
		if class := strings.TrimPrefix(strings.ToLower(read(filepath.Join(dir, "class"))), "0x"); len(class) >= 2 {
			d.Class = class
			d.ClassName = pciClasses[class[:2]]
		}
		if driver, err := os.Readlink(filepath.Join(dir, "driver")); err == nil {
			d.Driver = filepath.Base(driver)
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	names(root, out)
	return out, nil
}
func hexID(s string) string { return strings.TrimPrefix(strings.ToLower(s), "0x") }

// names resolves vendor and device names from the host's pci.ids, if installed.
func names(root string, devices []PCIDevice) {
	if len(devices) == 0 {
		return
	}
	var f *os.File
	for _, p := range []string{"usr/share/hwdata/pci.ids", "usr/share/misc/pci.ids", "usr/share/pci.ids"} {
		if file, err := os.Open(filepath.Join(root, p)); err == nil {
			f = file
			break
		}
	}
	if f == nil {
		return
	}
	defer f.Close()
	vendors, products := map[string]string{}, map[string]string{}
	for _, d := range devices {
		vendors[d.VendorID] = ""
		products[d.VendorID+":"+d.DeviceID] = ""
	}
	scanner := bufio.NewScanner(io.LimitReader(f, 16<<20))
	vendor := ""
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" || line[0] == '#' {
			continue
		}
		if strings.HasPrefix(line, "C ") {
			break // Class definitions follow the vendor list.
		}
		if line[0] != '\t' {
			id, name, ok := strings.Cut(line, "  ")
			vendor = ""
			if _, wanted := vendors[id]; ok && wanted {
				vendor = id
				vendors[id] = name
			}
		} else if vendor != "" && !strings.HasPrefix(line, "\t\t") {
			id, name, ok := strings.Cut(strings.TrimPrefix(line, "\t"), "  ")
			if _, wanted := products[vendor+":"+id]; ok && wanted {
				products[vendor+":"+id] = name
			}
		}
	}
	for i := range devices {
		devices[i].VendorName = vendors[devices[i].VendorID]
		devices[i].DeviceName = products[devices[i].VendorID+":"+devices[i].DeviceID]
	}
}

// Disks lists block devices backed by hardware. Loop, RAM, device-mapper and
// software RAID devices have no device link and are excluded.
func Disks(root string) ([]Disk, error) {
	base := filepath.Join(root, "sys", "block")
	entries, err := os.ReadDir(base)
	if errors.Is(err, fs.ErrNotExist) {
		return []Disk{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Disk{}
	for _, e := range entries {
		dir := filepath.Join(base, e.Name())
		device := filepath.Join(dir, "device")
		if _, err := os.Stat(device); err != nil || len(out) >= maxDevices {
			continue
		}
		d := Disk{Name: e.Name(), Path: "/dev/" + e.Name(), SizeBytes: sectors(filepath.Join(dir, "size")), Model: read(filepath.Join(device, "model")), Vendor: read(filepath.Join(device, "vendor")), Serial: read(filepath.Join(device, "serial")), Rotational: read(filepath.Join(dir, "queue", "rotational")) == "1", Removable: read(filepath.Join(dir, "removable")) == "1", Partitions: []Partition{}}
		if d.Serial == "" {
			d.Serial = read(filepath.Join(device, "wwid"))
		}
		d.Transport = transport(e.Name(), dir)
		children, _ := os.ReadDir(dir)
		for _, c := range children {
			if _, err := os.Stat(filepath.Join(dir, c.Name(), "partition")); err == nil {
				d.Partitions = append(d.Partitions, Partition{c.Name(), sectors(filepath.Join(dir, c.Name(), "size"))})
			}
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
func sectors(p string) int64 {
	n, _ := strconv.ParseInt(read(p), 10, 64)
	return n * 512 // sysfs always reports 512-byte sectors.
}
func transport(name, dir string) string {
	if strings.HasPrefix(name, "nvme") {
		return "nvme"
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		resolved = dir
	}
	resolved = filepath.ToSlash(resolved)
	for _, t := range []string{"usb", "virtio", "mmc", "ata", "scsi"} {
		if strings.Contains(resolved, "/"+t) {
			return t
		}
	}
	return ""
}

func open(root string) (*os.Root, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, &Error{503, "The configured host root is unavailable"}
	}
	return r, nil
}
func relative(p string) (string, string, error) {
	clean, err := CleanPath(p)
	if err != nil {
		return "", "", err
	}
	if clean == "/" {
		return clean, ".", nil
	}
	return clean, strings.TrimPrefix(clean, "/"), nil
}
func fileError(err error) error {
	var hostErr *Error
	switch {
	case errors.As(err, &hostErr):
		return err
	case errors.Is(err, fs.ErrNotExist):
		return &Error{404, "Path not found"}
	case errors.Is(err, fs.ErrPermission):
		return &Error{403, "The agent cannot read this path"}
	case strings.Contains(err.Error(), "escapes"):
		return &Error{400, "Path or link leaves the host root"}
	default:
		return err
	}
}

func List(root, p string) (*Listing, error) {
	clean, rel, err := relative(p)
	if err != nil {
		return nil, err
	}
	r, err := open(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return listIn(r, clean, rel)
}

// listIn lists the folder rel in r; clean is the path to report.
func listIn(r *os.Root, clean, rel string) (*Listing, error) {
	f, err := r.Open(rel)
	if err != nil {
		return nil, fileError(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fileError(err)
	}
	if !info.IsDir() {
		return nil, &Error{400, "Not a directory"}
	}
	entries, err := f.ReadDir(MaxEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fileError(err)
	}
	out := &Listing{Path: clean, Entries: []Entry{}}
	if len(entries) > MaxEntries {
		entries, out.Truncated = entries[:MaxEntries], true
	}
	for _, e := range entries {
		// Part files are uploads in progress, hidden as the file channel
		// hides them.
		if IsPart(e.Name()) {
			continue
		}
		item := Entry{Name: e.Name(), Type: "other"}
		if info, err := e.Info(); err == nil {
			item.Size, item.Mode, item.Modified = info.Size(), info.Mode().String(), info.ModTime().UTC()
		}
		switch t := e.Type(); {
		case t.IsDir():
			item.Type = "directory"
		case t.IsRegular():
			item.Type = "file"
		case t&fs.ModeSymlink != 0:
			item.Type = "symlink"
			item.Target, _ = r.Readlink(path.Join(rel, e.Name()))
		}
		out.Entries = append(out.Entries, item)
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		if (a.Type == "directory") != (b.Type == "directory") {
			return a.Type == "directory"
		}
		return a.Name < b.Name
	})
	return out, nil
}

func Read(root, p string) (*File, error) {
	clean, rel, err := relative(p)
	if err != nil {
		return nil, err
	}
	r, err := open(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	f, info, err := OpenRead(r, rel)
	if errors.Is(err, errNotRegular) {
		return nil, &Error{400, "Only regular files can be downloaded"}
	}
	if err != nil {
		return nil, fileError(err)
	}
	defer f.Close()
	limit := fmt.Sprintf("File exceeds the %d MiB download limit", MaxFileBytes>>20)
	if info.Size() > MaxFileBytes {
		return nil, &Error{400, limit}
	}
	// Pseudo-files can report a zero size, so bound the actual read as well.
	content, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return nil, fileError(err)
	}
	if len(content) > MaxFileBytes {
		return nil, &Error{400, limit}
	}
	sum := sha256.Sum256(content)
	return &File{Path: clean, Name: path.Base(clean), Size: int64(len(content)), Modified: info.ModTime().UTC(), SHA256: hex.EncodeToString(sum[:]), Content: content}, nil
}

// Hash returns the SHA-256 (hex) of length bytes of a regular file from
// offset, or of everything from offset when length is negative, and how many
// bytes it covered. The file channel uses it to verify an upload before it
// is committed.
func Hash(root, p string, offset, length int64) (string, int64, error) {
	_, rel, err := relative(p)
	if err != nil {
		return "", 0, err
	}
	if offset < 0 {
		return "", 0, &Error{400, "Offset must not be negative"}
	}
	r, err := open(root)
	if err != nil {
		return "", 0, err
	}
	defer r.Close()
	f, _, err := OpenRead(r, rel)
	if errors.Is(err, errNotRegular) {
		return "", 0, &Error{400, "Only regular files can be hashed"}
	}
	if err != nil {
		return "", 0, fileError(err)
	}
	defer f.Close()
	var src io.Reader = io.NewSectionReader(f, offset, 1<<62)
	if length >= 0 {
		src = io.LimitReader(src, length)
	}
	h := sha256.New()
	n, err := io.Copy(h, src)
	if err != nil {
		return "", 0, fileError(err)
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// OpenRoot opens the host root for the file channel's reads, which os.Root
// confines to it: neither ".." nor a link may leave it.
func OpenRoot(root string) (*os.Root, error) { return open(root) }

// Relative cleans an absolute host path and returns it with its form
// relative to the host root ("." for the root itself).
func Relative(p string) (clean, rel string, err error) { return relative(p) }

// FileError turns a file system error from a read into a host error with
// its status ("Path not found", "Path or link leaves the host root" …).
func FileError(err error) error { return fileError(err) }

// Status is how long the host has run and whether it needs a restart.
// RebootRequired comes from the distribution's own flag
// (/run/reboot-required on Debian and Ubuntu, with the packages asking for
// it) or from a kernel installed after the running one.
type Status struct {
	UptimeSeconds  float64   `json:"uptimeSeconds"`
	BootTime       time.Time `json:"bootTime"`
	RunningKernel  string    `json:"runningKernel"`
	RebootRequired bool      `json:"rebootRequired"`
	RebootReasons  []string  `json:"rebootReasons"`
	RebootPackages []string  `json:"rebootPackages"`
}

// hostFile reads a file of the host: under root, or, for kernel files a
// container shares with its host, the agent's own.
func hostFile(root, p string) string {
	if s := read(filepath.Join(root, p)); s != "" {
		return s
	}
	if strings.HasPrefix(p, "/proc/") {
		return read(p)
	}
	return ""
}

// HostStatus reads the host's uptime and restart needs.
func HostStatus(root string, now time.Time) (*Status, error) {
	s := &Status{RebootReasons: []string{}, RebootPackages: []string{}}
	fields := strings.Fields(hostFile(root, "/proc/uptime"))
	if len(fields) > 0 {
		if up, err := strconv.ParseFloat(fields[0], 64); err == nil {
			s.UptimeSeconds = up
			s.BootTime = now.Add(-time.Duration(up * float64(time.Second))).UTC().Round(time.Second)
		}
	}
	s.RunningKernel = hostFile(root, "/proc/sys/kernel/osrelease")
	for _, flag := range []string{"/run/reboot-required", "/var/run/reboot-required"} {
		if _, err := os.Stat(filepath.Join(root, flag)); err == nil {
			s.RebootRequired = true
			s.RebootReasons = append(s.RebootReasons, "The system asks for a restart ("+flag+")")
			for _, pkg := range strings.Fields(read(filepath.Join(root, flag+".pkgs"))) {
				if !slices.Contains(s.RebootPackages, pkg) {
					s.RebootPackages = append(s.RebootPackages, pkg)
				}
			}
			break
		}
	}
	// A kernel installed after the running one waits for a restart.
	if s.RunningKernel != "" {
		var running, newest os.FileInfo
		for _, dir := range []string{"/lib/modules", "/usr/lib/modules"} {
			entries, err := os.ReadDir(filepath.Join(root, dir))
			if err != nil {
				continue
			}
			for _, e := range entries {
				info, err := e.Info()
				if err != nil || !e.IsDir() {
					continue
				}
				if e.Name() == s.RunningKernel {
					running = info
				} else if newest == nil || info.ModTime().After(newest.ModTime()) {
					newest = info
				}
			}
		}
		switch {
		case running == nil && newest != nil:
			s.RebootRequired = true
			s.RebootReasons = append(s.RebootReasons, "The running kernel "+s.RunningKernel+" is no longer installed; "+newest.Name()+" is")
		case running != nil && newest != nil && newest.ModTime().After(running.ModTime()):
			s.RebootRequired = true
			s.RebootReasons = append(s.RebootReasons, "Kernel "+newest.Name()+" was installed after the running "+s.RunningKernel)
		}
	}
	return s, nil
}
