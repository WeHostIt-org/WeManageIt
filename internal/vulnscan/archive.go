package vulnscan

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// An image export (GET /images/{id}/get, docker save) comes in one of
// two formats, or both at once:
//   - a Docker archive: manifest.json lists the images, each with its
//     config and layers. Docker before 25 writes only this;
//   - an OCI image layout: index.json and blobs/sha256/. Docker 25 and
//     later write it beside manifest.json, and Docker's containerd image
//     store may write an index of every platform the image has, with
//     attestations and only the local platform's blobs.
//
// Trivy's --input reads a file as a Docker archive with exactly one image,
// and otherwise as an OCI layout directory, whose first manifest must be an
// image. ScanExport gives it the export in a form it reads.

const (
	ociIndex      = "application/vnd.oci.image.index.v1+json"
	dockerList    = "application/vnd.docker.distribution.manifest.list.v2+json"
	ociManifest   = "application/vnd.oci.image.manifest.v1+json"
	dockerImage   = "application/vnd.docker.distribution.manifest.v2+json"
	metadataLimit = 4 << 20
)

type exportEntry struct {
	Config   string
	RepoTags []string
	Layers   []string
}

type descriptor struct {
	MediaType   string            `json:"mediaType"`
	Digest      string            `json:"digest"`
	Size        int64             `json:"size"`
	Annotations map[string]string `json:"annotations,omitempty"`
	Platform    *struct {
		OS           string `json:"os"`
		Architecture string `json:"architecture"`
		Variant      string `json:"variant,omitempty"`
	} `json:"platform,omitempty"`
}

// imageExport is what an export holds, read without its layers.
type imageExport struct {
	path     string
	names    map[string]bool
	files    map[string][]byte
	manifest []exportEntry
	index    []descriptor
	layout   bool
}

func readExport(archive string) (*imageExport, error) {
	f, err := os.Open(archive)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	x := &imageExport{path: archive, names: map[string]bool{}, files: map[string][]byte{}}
	tr := tar.NewReader(f)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, exportError(f, err)
		}
		name := path.Clean(strings.TrimPrefix(h.Name, "./"))
		x.names[name] = true
		// Manifests, indexes and configs are small; layers are not read.
		if h.Typeflag == tar.TypeReg && h.Size <= metadataLimit && (name == "manifest.json" || name == "index.json" || strings.HasPrefix(name, "blobs/")) {
			b, err := io.ReadAll(tr)
			if err != nil {
				return nil, exportError(f, err)
			}
			x.files[name] = b
		}
	}
	if len(x.names) == 0 {
		return nil, errors.New("The image export is empty: Docker sent no files")
	}
	if b, ok := x.files["manifest.json"]; ok {
		if err = json.Unmarshal(b, &x.manifest); err != nil {
			return nil, fmt.Errorf("The image export's manifest.json is invalid: %w", err)
		}
	}
	if b, ok := x.files["index.json"]; ok {
		var index struct{ Manifests []descriptor }
		if err = json.Unmarshal(b, &index); err != nil {
			return nil, fmt.Errorf("The image export's index.json is invalid: %w", err)
		}
		x.index, x.layout = index.Manifests, true
	}
	return x, nil
}

// exportError says why an export is not a whole tar archive. Docker streams
// exports: when one fails after it has started (as the containerd image
// store's does for a multi-platform image whose other platforms it does not
// have), it can only append its error to what it sent.
func exportError(f *os.File, err error) error {
	size := int64(0)
	if st, statErr := f.Stat(); statErr == nil {
		size = st.Size()
	}
	tail := make([]byte, min(size, 64<<10))
	if n, _ := f.ReadAt(tail, size-int64(len(tail))); n > 0 {
		tail = tail[:n]
		if i := bytes.LastIndex(tail, []byte(`{"errorDetail"`)); i >= 0 {
			var m struct {
				Error       string
				ErrorDetail struct{ Message string }
			}
			if json.NewDecoder(bytes.NewReader(tail[i:])).Decode(&m) == nil && (m.ErrorDetail.Message != "" || m.Error != "") {
				message := m.ErrorDetail.Message
				if message == "" {
					message = m.Error
				}
				return fmt.Errorf("Docker could not export the image: %s", message)
			}
		}
	}
	return fmt.Errorf("The image export is truncated or not a tar archive (%d bytes): %w", size, err)
}

func blobName(digest string) string {
	algorithm, hex, _ := strings.Cut(digest, ":")
	return "blobs/" + algorithm + "/" + hex
}

// hexOf is a digest or image ID without its algorithm.
func hexOf(s string) string {
	_, hex, ok := strings.Cut(s, ":")
	if !ok {
		return s
	}
	return hex
}

// platformOf reads os/architecture[/variant] from an image config.
func platformOf(config []byte) string {
	var c struct{ OS, Architecture, Variant string }
	if json.Unmarshal(config, &c) != nil || c.OS == "" {
		return ""
	}
	p := c.OS + "/" + c.Architecture
	if c.Variant != "" {
		p += "/" + c.Variant
	}
	return p
}

// dockerEntry picks the image in manifest.json: the one whose config is
// the image ID (Docker's own image store), or the one for the platform.
func (x *imageExport) dockerEntry(imageID, platform string) (exportEntry, bool) {
	if len(x.manifest) == 1 {
		return x.manifest[0], true
	}
	for _, e := range x.manifest {
		if strings.TrimSuffix(path.Base(e.Config), ".json") == hexOf(imageID) {
			return e, true
		}
	}
	matches := []exportEntry{}
	for _, e := range x.manifest {
		config := x.files[path.Clean(e.Config)]
		if platformOf(config) == platform && x.complete(e.Layers) {
			matches = append(matches, e)
		}
	}
	if len(matches) == 1 {
		return matches[0], true
	}
	return exportEntry{}, false
}

func (x *imageExport) complete(files []string) bool {
	for _, f := range files {
		if !x.names[path.Clean(f)] {
			return false
		}
	}
	return true
}

// layoutImage picks the image manifest in index.json: under an index
// (Docker's containerd image store names the image by its index), the one
// for the platform whose blobs the export has, never an attestation.
func (x *imageExport) layoutImage(imageID, platform string) (descriptor, bool) {
	var found []descriptor
	var walk func(list []descriptor, named bool, depth int)
	walk = func(list []descriptor, named bool, depth int) {
		for _, d := range list {
			switch d.MediaType {
			case ociIndex, dockerList:
				var index struct{ Manifests []descriptor }
				if depth < 4 && json.Unmarshal(x.files[blobName(d.Digest)], &index) == nil {
					walk(index.Manifests, named || hexOf(d.Digest) == hexOf(imageID), depth+1)
				}
			case ociManifest, dockerImage, "":
				if d.Annotations["vnd.docker.reference.type"] == "attestation-manifest" || (d.Platform != nil && d.Platform.OS == "unknown") {
					continue
				}
				var m struct {
					Config descriptor
					Layers []descriptor
				}
				if json.Unmarshal(x.files[blobName(d.Digest)], &m) != nil || m.Config.Digest == "" {
					continue
				}
				layers := []string{blobName(m.Config.Digest)}
				for _, l := range m.Layers {
					layers = append(layers, blobName(l.Digest))
				}
				if !x.complete(layers) {
					continue
				}
				if d.MediaType == "" {
					d.MediaType = ociManifest
				}
				exact := hexOf(d.Digest) == hexOf(imageID) || hexOf(m.Config.Digest) == hexOf(imageID)
				if exact || platformOf(x.files[blobName(m.Config.Digest)]) == platform || (named && platform == "") {
					if exact {
						found = append([]descriptor{d}, found...)
					} else {
						found = append(found, d)
					}
				}
			}
		}
	}
	walk(x.index, false, 0)
	if len(found) == 0 {
		return descriptor{}, false
	}
	return found[0], true
}

// writeDocker writes a Docker archive with only the chosen image.
func (x *imageExport) writeDocker(e exportEntry, out string) error {
	manifest, _ := json.Marshal([]exportEntry{e})
	return x.copyTar(func(tw *tar.Writer, name string, h *tar.Header, r io.Reader) error {
		if name == "manifest.json" {
			h.Size = int64(len(manifest))
			if err := tw.WriteHeader(h); err != nil {
				return err
			}
			_, err := tw.Write(manifest)
			return err
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		_, err := io.Copy(tw, r)
		return err
	}, out)
}

func (x *imageExport) copyTar(entry func(tw *tar.Writer, name string, h *tar.Header, r io.Reader) error, out string) error {
	in, err := os.Open(x.path)
	if err != nil {
		return err
	}
	defer in.Close()
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(f)
	tr := tar.NewReader(in)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err == nil {
			err = entry(tw, path.Clean(strings.TrimPrefix(h.Name, "./")), h, tr)
		}
		if err != nil {
			f.Close()
			return err
		}
	}
	if err = tw.Close(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// writeLayout extracts the OCI layout into dir, with an index.json naming
// only the chosen image manifest.
func (x *imageExport) writeLayout(d descriptor, dir string) error {
	in, err := os.Open(x.path)
	if err != nil {
		return err
	}
	defer in.Close()
	tr := tar.NewReader(in)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name := path.Clean(strings.TrimPrefix(h.Name, "./"))
		if h.Typeflag != tar.TypeReg || !(name == "oci-layout" || strings.HasPrefix(name, "blobs/")) || strings.Contains(name, "..") {
			continue
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		if err = os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		f, err := os.Create(target)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, tr)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
	}
	if !x.names["oci-layout"] {
		if err = os.WriteFile(filepath.Join(dir, "oci-layout"), []byte(`{"imageLayoutVersion":"1.0.0"}`), 0o600); err != nil {
			return err
		}
	}
	index, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": ociIndex, "manifests": []descriptor{d}})
	return os.WriteFile(filepath.Join(dir, "index.json"), index, 0o600)
}

// ScanExport runs scan on an image export in a form Trivy's --input
// reads: a Docker archive with only the image (the export itself when it
// has one image), or else, or when Trivy cannot read that, the export's
// OCI layout extracted beside it with only the image's manifest. imageID
// and platform (os/architecture[/variant]) say which image it is.
func ScanExport(archive, imageID, platform string, scan func(input string) error) error {
	x, err := readExport(archive)
	if err != nil {
		// Trivy would only say it is neither format.
		return err
	}
	if len(x.manifest) == 0 && !x.layout {
		// Not a format this knows: Trivy says what it makes of it.
		return scan(archive)
	}
	var docker error
	if e, ok := x.dockerEntry(imageID, platform); ok && x.complete(append([]string{e.Config}, e.Layers...)) {
		input := archive
		if len(x.manifest) > 1 {
			input = strings.TrimSuffix(archive, ".tar") + ".image.tar"
			if err = x.writeDocker(e, input); err != nil {
				return err
			}
			defer os.Remove(input)
		}
		if docker = scan(input); docker == nil || !x.layout {
			return docker
		}
	}
	if !x.layout {
		return fmt.Errorf("The image export has %d images in manifest.json, and none is %s for %s", len(x.manifest), hexOf(imageID)[:min(12, len(hexOf(imageID)))], platform)
	}
	d, ok := x.layoutImage(imageID, platform)
	if !ok {
		err = fmt.Errorf("The image export's OCI layout has no complete image manifest for %s", platform)
	} else {
		dir := strings.TrimSuffix(archive, ".tar") + ".layout"
		if err = os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		if err = x.writeLayout(d, dir); err != nil {
			return err
		}
		err = scan(dir)
	}
	if err != nil && docker != nil {
		return fmt.Errorf("as a Docker archive: %v; as an OCI image layout: %w", docker, err)
	}
	return err
}
