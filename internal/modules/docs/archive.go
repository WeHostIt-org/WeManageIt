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
// claims), a file packed beyond importMaxRatio to one is skipped, and
// archives inside are kept as files, never opened. What is skipped is
// named in the import's notes, so nothing is lost without a word.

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
	// importMaxRatio is how far one file may be packed.
	importMaxRatio = 100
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
		out = append(out, s)
	}
	if len(out) == 0 || len(out) > importMaxDepth {
		return "", false
	}
	return strings.Join(out, "/"), true
}

// readArchive unpacks a zip, tar or tar.gz archive in memory.
func readArchive(data []byte, lim importLimits) ([]srcFile, []string, error) {
	switch {
	case bytes.HasPrefix(data, []byte("PK\x03\x04")) || bytes.HasPrefix(data, []byte("PK\x05\x06")):
		return readZip(data, lim)
	case bytes.HasPrefix(data, []byte{0x1f, 0x8b}):
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, nil, errNotArchive
		}
		defer gz.Close()
		return readTar(gz, lim)
	case len(data) > 262 && string(data[257:262]) == "ustar":
		return readTar(bytes.NewReader(data), lim)
	}
	return nil, nil, errNotArchive
}

// archiveFiles collects files as they are read, with their notes.
type archiveFiles struct {
	lim   importLimits
	files []srcFile
	notes []string
	seen  map[string]bool
	total int64
	// skipped counts files skipped for each reason, so a large archive
	// gives a short note rather than thousands.
	skipped map[string][]string
}

func newArchiveFiles(lim importLimits) *archiveFiles {
	return &archiveFiles{lim: lim, seen: map[string]bool{}, skipped: map[string][]string{}}
}

func (a *archiveFiles) skip(reason, name string) {
	a.skipped[reason] = append(a.skipped[reason], name)
}

// add keeps one regular file; r is read at most to the file limit.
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
	if len(a.files) >= a.lim.Files {
		return fmt.Errorf("The archive holds more than %d files; import it in parts", a.lim.Files)
	}
	b, err := io.ReadAll(io.LimitReader(r, a.lim.File+1))
	if err != nil {
		a.skip("files that could not be read", p)
		return nil
	}
	if int64(len(b)) > a.lim.File {
		a.skip(fmt.Sprintf("files larger than %d MB", a.lim.File>>20), p)
		return nil
	}
	a.total += int64(len(b))
	if a.total > a.lim.Total {
		return fmt.Errorf("The archive unpacks to more than %d MB; import it in parts", a.lim.Total>>20)
	}
	a.seen[strings.ToLower(p)] = true
	a.files = append(a.files, srcFile{Path: p, Data: b})
	return nil
}

func (a *archiveFiles) done() ([]srcFile, []string) {
	reasons := make([]string, 0, len(a.skipped))
	for r := range a.skipped {
		reasons = append(reasons, r)
	}
	sort.Strings(reasons)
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
		a.notes = append(a.notes, fmt.Sprintf("Skipped %d %s: %s%s", len(names), r, strings.Join(shown, ", "), more))
	}
	sort.Slice(a.files, func(i, j int) bool { return a.files[i].Path < a.files[j].Path })
	return a.files, a.notes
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

func readZip(data []byte, lim importLimits) ([]srcFile, []string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, nil, errNotArchive
	}
	if len(zr.File) > lim.Files*2 {
		return nil, nil, fmt.Errorf("The archive holds more than %d files; import it in parts", lim.Files)
	}
	a := newArchiveFiles(lim)
	for _, f := range zr.File {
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
		case f.UncompressedSize64 > uint64(lim.File):
			a.skip(fmt.Sprintf("files larger than %d MB", lim.File>>20), printable(f.Name))
			continue
		case f.UncompressedSize64 > 1<<20 && f.CompressedSize64 > 0 && f.UncompressedSize64/f.CompressedSize64 > importMaxRatio:
			a.skip(fmt.Sprintf("files packed beyond %d to 1", importMaxRatio), printable(f.Name))
			continue
		}
		rc, err := f.Open()
		if err != nil {
			a.skip("files that could not be read", printable(f.Name))
			continue
		}
		err = a.add(f.Name, rc)
		rc.Close()
		if err != nil {
			return nil, nil, err
		}
	}
	files, notes := a.done()
	return files, notes, nil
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

func readTar(r io.Reader, lim importLimits) ([]srcFile, []string, error) {
	tr := tar.NewReader(&boundedReader{r: r, n: lim.Total + 64<<20})
	a := newArchiveFiles(lim)
	entries := 0
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if errors.Is(err, errArchiveLarge) {
			return nil, nil, fmt.Errorf("The archive unpacks to more than %d MB; import it in parts", lim.Total>>20)
		}
		if err != nil {
			if entries == 0 {
				return nil, nil, errNotArchive
			}
			return nil, nil, errors.New("The archive is damaged or cut short")
		}
		entries++
		if entries > lim.Files*2 {
			return nil, nil, fmt.Errorf("The archive holds more than %d files; import it in parts", lim.Files)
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
		if h.Size > lim.File {
			a.skip(fmt.Sprintf("files larger than %d MB", lim.File>>20), printable(h.Name))
			continue
		}
		if err := a.add(h.Name, tr); err != nil {
			return nil, nil, err
		}
	}
	files, notes := a.done()
	return files, notes, nil
}
