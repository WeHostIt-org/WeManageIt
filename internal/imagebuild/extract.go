package imagebuild

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
)

// MaxSource bounds the extracted size of a build source.
const MaxSource = 2 << 30

// Extract writes a tar archive (such as git archive output) into dir through
// os.Root, so neither ".." nor symbolic links can write outside it. Links
// pointing outside the directory are refused.
func Extract(dir string, archive io.Reader) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	var total int64
	reader := tar.NewReader(archive)
	for entries := 0; ; entries++ {
		h, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("Could not read the build source: %w", err)
		}
		if entries > 200000 {
			return errors.New("The build source has too many files")
		}
		name := path.Clean(strings.TrimPrefix(h.Name, "./"))
		if name == "." || path.IsAbs(h.Name) || name == ".." || strings.HasPrefix(name, "../") {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0750)
		case tar.TypeReg:
			if total += h.Size; total > MaxSource {
				return errors.New("The build source is larger than 2 GiB")
			}
			if err = root.MkdirAll(path.Dir(name), 0750); err != nil {
				return err
			}
			mode := fs.FileMode(0640)
			if h.Mode&0111 != 0 {
				mode = 0750
			}
			var f *os.File
			if f, err = root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode); err != nil {
				return err
			}
			_, err = io.Copy(f, io.LimitReader(reader, h.Size))
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
		case tar.TypeSymlink:
			resolved := path.Clean(path.Join(path.Dir(name), h.Linkname))
			if path.IsAbs(h.Linkname) || resolved == ".." || strings.HasPrefix(resolved, "../") {
				return fmt.Errorf("The build source links %s outside itself", name)
			}
			if err = root.MkdirAll(path.Dir(name), 0750); err == nil {
				err = root.Symlink(h.Linkname, name)
			}
		}
		if err != nil {
			return err
		}
	}
}
