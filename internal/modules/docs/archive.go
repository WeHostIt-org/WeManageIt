package docs

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"strings"
	"unicode/utf8"
)

// Archives given to an import are hostile. Reading one never writes to
// disk and never follows anything it holds: every name is cleaned (no
// absolute paths, drive letters, backslashes, "..", control characters or
// deep nesting), links and special files are skipped, every file and the
// whole are capped as they are unpacked (not by the sizes the archive
// claims), a file packed beyond importMaxRatio to one is skipped, the
// whole may not unpack beyond importMaxRatio times its size, and archives
// inside are kept as files, never opened. What is skipped is named in the
// import's notes, so nothing is lost without a word.
//
// An archive is read entry by entry from where it is stored (an
// io.ReaderAt over its stored chunks, importchunks.go): each file is
// handed on and let go before the next is read, so memory holds one file
// at a time, never the archive or what it unpacks to.

// srcFile is one file read from an import's source.
type srcFile struct {
	Path string
	Data []byte
}

// importLimits bound what one import reads.
type importLimits struct {
	Files int
	Total int64
	File  int64
}

const (
	// importMaxArchive is the largest archive an import takes.
	importMaxArchive = 256 << 20
	// importMaxDepth is how many folders deep a source path may go.
	importMaxDepth = 32
	// importMaxRatio is how far one file, or the whole archive, may be
	// packed.
	importMaxRatio = 100
	// importRatioFloor is the unpacked size below which the ratio is not
	// checked (a few small, very repetitive files are normal).
	importRatioFloor = 1 << 20
)

// defaultImportLimits are the bounds every import uses.
var defaultImportLimits = importLimits{Files: 20000, Total: 512 << 20, File: 25 << 20}

var errNotArchive = errors.New("The file is not a zip, tar or tar.gz archive")

// cleanSourcePath is a source file's path, relative, with "/" between
// parts; false when it cannot be one.
func cleanSourcePath(p string) (string, bool) {
	if p == "" || len(p) > 1024 || !utf8.ValidString(p) || strings.ContainsAny(p, "\\\x00") || strings.HasPrefix(p, "/") {
		return "", false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	var out []string
	for _, s := range strings.Split(p, "/") {
		switch s {
		case "", ".":
			continue
		case "..":
			return "", false
		}
		if len(out) == 0 && len(s) >= 2 && s[1] == ':' {
			return "", false
		}
		if len(s) > 255 {
			return "", false
		}
		out = append(out, s)
	}
	if len(out) == 0 || len(out) > importMaxDepth {
		return "", false
	}
	return strings.Join(out, "/"), true
}

// readArchive reads a whole archive held in memory, sorted by path. Only
// tests and small sources use it; imports stream (streamArchive).
func readArchive(data []byte, lim importLimits) ([]srcFile, []string, error) {
	var files []srcFile
	notes, err := streamArchive(bytes.NewReader(data), int64(len(data)), lim, func(f srcFile) error {
		files = append(files, f)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, notes, nil
}

// streamArchive reads a zip, tar or tar.gz archive of size bytes from ra
// one file at a time, handing each to visit; a file's bytes are not kept
// once visit returns. It returns the notes on what was skipped.
func streamArchive(ra io.ReaderAt, size int64, lim importLimits, visit func(srcFile) error) ([]string, error) {
	head := make([]byte, 512)
	n, err := ra.ReadAt(head, 0)
	if err != nil && err != io.EOF {
		return nil, err
	}
	kind, _, err := readArchiveHead(head[:n])
	if err != nil {
		return nil, err
	}
	a := newArchiveFiles(lim, size, visit)
	switch kind {
	case "zip":
		err = readZip(ra, size, a)
	case "tar.gz":
		gz, gerr := gzip.NewReader(io.NewSectionReader(ra, 0, size))
		if gerr != nil {
			return nil, errNotArchive
		}
		defer gz.Close()
		err = readTar(gz, a)
	default:
		err = readTar(io.NewSectionReader(ra, 0, size), a)
	}
	if err != nil {
		return nil, err
	}
	return a.done(), nil
}

// archiveFiles hands on files as they are read, and keeps the notes.
type archiveFiles struct {
	lim   importLimits
	visit func(srcFile) error
	// size is the archive's own size: the whole may unpack to at most
	// importMaxRatio times it.
	size  int64
	files int
	seen  map[string]bool
	// total is every byte unpacked so far, from files kept or not.
	total int64
	// skipped counts files skipped for each reason, so a large archive
	// gives a short note rather than thousands.
	skipped map[string][]string
}

func newArchiveFiles(lim importLimits, size int64, visit func(srcFile) error) *archiveFiles {
	return &archiveFiles{lim: lim, size: size, visit: visit, seen: map[string]bool{}, skipped: map[string][]string{}}
}

func (a *archiveFiles) skip(reason, name string) {
	if len(a.skipped[reason]) < 5 {
		a.skipped[reason] = append(a.skipped[reason], name)
	} else {
		// Past five, only the count is shown: keep a placeholder.
		a.skipped[reason] = append(a.skipped[reason], "")
	}
}

// unpacked is the most the whole archive may unpack to.
func (a *archiveFiles) unpacked() int64 {
	return min(a.lim.Total, max(a.size*importMaxRatio, importRatioFloor))
}

// errUnpacked is the error for an archive that unpacks to too much.
func (a *archiveFiles) errUnpacked() error {
	if a.unpacked() < a.lim.Total {
		return fmt.Errorf("The archive unpacks to more than %d times its size, which looks like an archive built to fill the server; it was not read", importMaxRatio)
	}
	return fmt.Errorf("The archive unpacks to more than %d MB; import it in parts", a.lim.Total>>20)
}

// countingReader counts what is read through it.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// add reads one regular file, at most to the file limit, and hands it on.
func (a *archiveFiles) add(name string, r io.Reader) error {
	p, ok := cleanSourcePath(name)
	if !ok {
		a.skip("names that could leave the import's folder or are not readable", printable(name))
		return nil
	}
	if a.seen[strings.ToLower(p)] {
		a.skip("files whose name repeats one already read (letter case aside)", p)
		return nil
	}
	if a.files >= a.lim.Files {
		return fmt.Errorf("The archive holds more than %d files; import it in parts", a.lim.Files)
	}
	cr := &countingReader{r: r}
	b, err := io.ReadAll(io.LimitReader(cr, a.lim.File+1))
	// Whatever was unpacked counts, kept or not.
	a.total += cr.n
	if a.total > a.unpacked() {
		return a.errUnpacked()
	}
	if err != nil {
		a.skip("files that could not be read", p)
		return nil
	}
	if int64(len(b)) > a.lim.File {
		a.skip(fmt.Sprintf("files larger than %d MB", a.lim.File>>20), p)
		return nil
	}
	a.seen[strings.ToLower(p)] = true
	a.files++
	return a.visit(srcFile{Path: p, Data: b})
}

func (a *archiveFiles) done() []string {
	reasons := make([]string, 0, len(a.skipped))
	for r := range a.skipped {
		reasons = append(reasons, r)
	}
	sort.Strings(reasons)
	var notes []string
	for _, r := range reasons {
		names := a.skipped[r]
		shown := names
		if len(shown) > 5 {
			shown = shown[:5]
		}
		more := ""
		if len(names) > len(shown) {
			more = fmt.Sprintf(" and %d more", len(names)-len(shown))
		}
		notes = append(notes, fmt.Sprintf("Skipped %d %s: %s%s", len(names), r, strings.Join(shown, ", "), more))
	}
	return notes
}

// printable shows an unsafe name in a note without control characters.
func printable(s string) string {
	s = strings.ToValidUTF8(s, "?")
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '?'
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 120 {
		s = string(r[:120]) + "…"
	}
	return s
}

// readZip reads the entries in the order of their names, from the
// archive's directory; an entry is opened only when it passes the checks
// its header allows.
func readZip(ra io.ReaderAt, size int64, a *archiveFiles) error {
	zr, err := zip.NewReader(ra, size)
	if err != nil {
		return errNotArchive
	}
	if len(zr.File) > a.lim.Files*2 {
		return fmt.Errorf("The archive holds more than %d files; import it in parts", a.lim.Files)
	}
	list := append([]*zip.File(nil), zr.File...)
	sort.SliceStable(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	for _, f := range list {
		mode := f.Mode()
		switch {
		case mode.IsDir() || strings.HasSuffix(f.Name, "/"):
			continue
		case mode&fs.ModeSymlink != 0 || mode&(fs.ModeType&^fs.ModeDir) != 0:
			a.skip("links and special files (never followed)", printable(f.Name))
			continue
		case f.Flags&0x1 != 0:
			a.skip("encrypted files", printable(f.Name))
			continue
		case f.UncompressedSize64 > uint64(a.lim.File):
			a.skip(fmt.Sprintf("files larger than %d MB", a.lim.File>>20), printable(f.Name))
			continue
		case f.UncompressedSize64 > importRatioFloor && (f.CompressedSize64 == 0 || f.UncompressedSize64/f.CompressedSize64 > importMaxRatio):
			a.skip(fmt.Sprintf("files packed beyond %d to 1", importMaxRatio), printable(f.Name))
			continue
		}
		rc, err := f.Open()
		if err != nil {
			a.skip("files that could not be read", printable(f.Name))
			continue
		}
		// The reader stops at the size the directory gives, so a file
		// cannot unpack to more than it claims.
		err = a.add(f.Name, rc)
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// boundedReader fails once more than n bytes were read: the archive's
// whole unpacked size, links and skipped entries included.
type boundedReader struct {
	r io.Reader
	n int64
}

var errArchiveLarge = errors.New("archive too large")

func (b *boundedReader) Read(p []byte) (int, error) {
	if b.n <= 0 {
		return 0, errArchiveLarge
	}
	if int64(len(p)) > b.n {
		p = p[:b.n]
	}
	n, err := b.r.Read(p)
	b.n -= int64(n)
	return n, err
}

func readTar(r io.Reader, a *archiveFiles) error {
	// Headers, padding and skipped entries count towards the whole too.
	tr := tar.NewReader(&boundedReader{r: r, n: a.unpacked() + 1<<20})
	entries := 0
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if errors.Is(err, errArchiveLarge) {
			return a.errUnpacked()
		}
		if err != nil {
			if entries == 0 {
				return errNotArchive
			}
			return errors.New("The archive is damaged or cut short")
		}
		entries++
		if entries > a.lim.Files*2 {
			return fmt.Errorf("The archive holds more than %d files; import it in parts", a.lim.Files)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeReg, tar.TypeRegA:
		case tar.TypeSymlink, tar.TypeLink:
			a.skip("links and special files (never followed)", printable(h.Name))
			continue
		case tar.TypeXGlobalHeader, tar.TypeXHeader, tar.TypeGNULongName, tar.TypeGNULongLink:
			continue
		default:
			a.skip("links and special files (never followed)", printable(h.Name))
			continue
		}
		if h.Size > a.lim.File {
			a.skip(fmt.Sprintf("files larger than %d MB", a.lim.File>>20), printable(h.Name))
			continue
		}
		if err := a.add(h.Name, tr); err != nil {
			if errors.Is(err, errArchiveLarge) {
				return a.errUnpacked()
			}
			return err
		}
	}
	return nil
}
