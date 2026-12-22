package stacks

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Copying a Stack's directory: every file with its owner, mode, times,
// extended attributes, hard links and symbolic links (never followed),
// then a check of the copy against the original. The original is only read.

// treeSize is what a directory holds.
type treeSize struct {
	Bytes, Files int64
	// Unreadable are files this process cannot read, Special devices it
	// cannot copy and Sockets, which the program that made them makes again.
	Unreadable, Special, Sockets []string
	// Links are symbolic links that name the directory by its own path.
	Links []string
	// Mounted are directories another file system is mounted on.
	Mounted []string
}

const maxTreeNames = 10

func note(list *[]string, name string) {
	if len(*list) < maxTreeNames {
		*list = append(*list, name)
	}
}

// under reports whether p is dir or below it. Both are clean.
func under(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// measureTree walks dir without changing it. read also opens every file to
// find the ones that cannot be read.
func measureTree(ctx context.Context, dir string, read bool) (treeSize, error) {
	var size treeSize
	seen := map[[2]uint64]bool{}
	top, err := os.Lstat(dir)
	if err != nil {
		return size, err
	}
	device, hasDevice := deviceOf(top)
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, _ := filepath.Rel(dir, p)
		if err != nil {
			note(&size.Unreadable, rel)
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			note(&size.Unreadable, rel)
			return nil
		}
		if dev, ok := deviceOf(info); ok && hasDevice && dev != device && info.IsDir() {
			note(&size.Mounted, rel)
		}
		mode := info.Mode()
		switch {
		case mode.IsDir():
			return nil
		case mode&fs.ModeSymlink != 0:
			if target, err := os.Readlink(p); err == nil && filepath.IsAbs(target) && under(filepath.Clean(target), dir) {
				note(&size.Links, rel)
			}
		case mode&fs.ModeSocket != 0:
			note(&size.Sockets, rel)
			return nil
		case mode&(fs.ModeDevice|fs.ModeCharDevice|fs.ModeIrregular) != 0:
			note(&size.Special, rel)
			return nil
		case mode.IsRegular():
			if id, links, ok := fileID(info); !ok || links < 2 || !seen[id] {
				size.Bytes += info.Size()
				if ok && links > 1 {
					seen[id] = true
				}
			}
			if read {
				f, err := os.Open(p)
				if err != nil {
					note(&size.Unreadable, rel)
				} else {
					f.Close()
				}
			}
		}
		size.Files++
		return nil
	})
	return size, err
}

// progressEvery is how often a long copy says how far it is.
const progressEvery = 15 * time.Second

// copyTree copies the directory from to the new directory to.
func copyTree(ctx context.Context, from, to string, total int64, out io.Writer) error {
	src, err := os.OpenRoot(from)
	if err != nil {
		return err
	}
	defer src.Close()
	linked := map[[2]uint64]string{}
	skipped := map[string]bool{}
	type folder struct {
		rel  string
		info fs.FileInfo
	}
	folders := []folder{}
	var copied int64
	last := time.Now()
	meta := func(rel string, info fs.FileInfo) error {
		attr, err := copyMetadata(filepath.Join(from, rel), filepath.Join(to, rel), info)
		if attr != "" && !skipped[attr] {
			skipped[attr] = true
			fmt.Fprintf(out, "The extended attribute %s could not be kept (first at %s).\n", attr, rel)
		}
		if err != nil {
			return fmt.Errorf("Could not give %s its owner, mode and times: %w", rel, err)
		}
		return nil
	}
	err = filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		mode := info.Mode()
		switch {
		case mode.IsDir():
			// Written into before it gets its own mode and times.
			folders = append(folders, folder{rel, info})
			return os.Mkdir(target, 0o700)
		case mode&fs.ModeSymlink != 0:
			link, err := src.Readlink(rel)
			if err != nil {
				return err
			}
			if err = os.Symlink(link, target); err != nil {
				return err
			}
			return meta(rel, info)
		case mode&fs.ModeSocket != 0:
			return nil
		case mode&fs.ModeNamedPipe != 0:
			if err := copyFIFO(target, info); err != nil {
				return err
			}
			return meta(rel, info)
		case !mode.IsRegular():
			return fmt.Errorf("%s is a device, which cannot be copied", rel)
		}
		id, links, known := fileID(info)
		if known && links > 1 {
			if first, ok := linked[id]; ok {
				return os.Link(filepath.Join(to, first), target)
			}
			linked[id] = rel
		}
		in, err := src.Open(rel)
		if err != nil {
			return err
		}
		f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			in.Close()
			return err
		}
		n, err := io.Copy(f, &contextReader{ctx: ctx, r: in})
		in.Close()
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return fmt.Errorf("Could not copy %s: %w", rel, err)
		}
		copied += n
		if time.Since(last) > progressEvery {
			last = time.Now()
			fmt.Fprintf(out, "Copied %s of %s.\n", sizeText(copied), sizeText(total))
		}
		return meta(rel, info)
	})
	if err != nil {
		return err
	}
	// Deepest first, so a directory's times are not changed again.
	for i := len(folders) - 1; i >= 0; i-- {
		if err := meta(folders[i].rel, folders[i].info); err != nil {
			return err
		}
	}
	return nil
}

// contextReader stops a copy when ctx ends.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// verifyTree compares the copy with the original: the same files, each of
// the same kind, size, mode, owner and link target and, with checksums, the
// same content. It returns how many files and bytes it compared.
func verifyTree(ctx context.Context, from, to string, checksums bool) (files, size int64, err error) {
	err = filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		a, err := d.Info()
		if err != nil {
			return err
		}
		if a.Mode()&fs.ModeSocket != 0 {
			return nil
		}
		copyPath := filepath.Join(to, rel)
		b, err := os.Lstat(copyPath)
		if err != nil {
			return fmt.Errorf("The copy lacks %s", rel)
		}
		if a.Mode() != b.Mode() || !sameOwner(a, b) {
			return fmt.Errorf("The copy of %s has another type, mode or owner", rel)
		}
		if a.IsDir() {
			return nil
		}
		files++
		if a.Mode()&fs.ModeSymlink != 0 {
			x, err1 := os.Readlink(p)
			y, err2 := os.Readlink(copyPath)
			if err1 != nil || err2 != nil || x != y {
				return fmt.Errorf("The copy of the symbolic link %s differs", rel)
			}
			return nil
		}
		if !a.Mode().IsRegular() {
			return nil
		}
		if a.Size() != b.Size() {
			return fmt.Errorf("The copy of %s has %d bytes, the original %d", rel, b.Size(), a.Size())
		}
		size += a.Size()
		if checksums {
			x, err := fileSum(ctx, p)
			if err != nil {
				return err
			}
			y, err := fileSum(ctx, copyPath)
			if err != nil {
				return err
			}
			if !bytes.Equal(x, y) {
				return fmt.Errorf("The copy of %s has other content than the original", rel)
			}
		}
		return nil
	})
	if err != nil {
		return files, size, err
	}
	// Nothing besides what the original has.
	var copies int64
	err = filepath.WalkDir(to, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			copies++
		}
		return err
	})
	if err == nil && copies != files {
		err = fmt.Errorf("The copy has %d files, the original %d", copies, files)
	}
	return files, size, err
}

func fileSum(ctx context.Context, p string) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, &contextReader{ctx: ctx, r: f}); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// emptyOrMissing reports whether p can take the copy.
func emptyOrMissing(p string) (bool, error) {
	info, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, nil
	}
	f, err := os.Open(p)
	if err != nil {
		return false, err
	}
	defer f.Close()
	_, err = f.Readdirnames(1)
	if errors.Is(err, io.EOF) {
		return true, nil
	}
	return false, err
}

func sizeText(n int64) string {
	units := []string{"KiB", "MiB", "GiB", "TiB"}
	if n < 1024 {
		return fmt.Sprintf("%d bytes", n)
	}
	v, unit := float64(n)/1024, 0
	for v >= 1024 && unit < len(units)-1 {
		v, unit = v/1024, unit+1
	}
	return fmt.Sprintf("%.1f %s", v, units[unit])
}
