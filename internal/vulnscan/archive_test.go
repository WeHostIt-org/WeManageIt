package vulnscan

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func writeTar(t *testing.T, file string, entries [][2]any) {
	t.Helper()
	var out bytes.Buffer
	tw := tar.NewWriter(&out)
	for _, e := range entries {
		b := e[1].([]byte)
		tw.WriteHeader(&tar.Header{Name: e[0].(string), Mode: 0o644, Size: int64(len(b)), Typeflag: tar.TypeReg})
		tw.Write(b)
	}
	tw.Close()
	if err := os.WriteFile(file, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// platformImage is one platform's image: its layer, config and manifest.
type platformImage struct {
	layer, config, manifest []byte
}

func newPlatformImage(arch string) platformImage {
	var layer bytes.Buffer
	tw := tar.NewWriter(&layer)
	content := []byte("ID=alpine\n")
	tw.WriteHeader(&tar.Header{Name: "etc/os-release", Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg})
	tw.Write(content)
	tw.Close()
	config, _ := json.Marshal(map[string]any{"architecture": arch, "os": "linux", "rootfs": map[string]any{"type": "layers", "diff_ids": []string{digestOf(layer.Bytes())}}})
	manifest, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": ociManifest,
		"config": map[string]any{"mediaType": "application/vnd.oci.image.config.v1+json", "digest": digestOf(config), "size": len(config)},
		"layers": []map[string]any{{"mediaType": "application/vnd.oci.image.layer.v1.tar", "digest": digestOf(layer.Bytes()), "size": layer.Len()}}})
	return platformImage{layer.Bytes(), config, manifest}
}

func (p platformImage) blobs() [][2]any {
	return [][2]any{{blobName(digestOf(p.manifest)), p.manifest}, {blobName(digestOf(p.config)), p.config}, {blobName(digestOf(p.layer)), p.layer}}
}

func (p platformImage) entry(tag string) map[string]any {
	return map[string]any{"Config": blobName(digestOf(p.config)), "RepoTags": []string{tag}, "Layers": []string{blobName(digestOf(p.layer))}}
}

// trivyReads reads an input as Trivy's --input does: a file as a Docker
// archive with one image, otherwise a directory as an OCI layout whose
// first manifest is an image with all its blobs.
func trivyReads(input string) error {
	st, err := os.Stat(input)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		x, err := readExport(input)
		if err != nil {
			return err
		}
		if len(x.manifest) != 1 || !x.complete(append([]string{x.manifest[0].Config}, x.manifest[0].Layers...)) {
			return fmt.Errorf("unable to open %s as an OCI Image: stat %s/index.json: not a directory", input, input)
		}
		return nil
	}
	var index struct{ Manifests []descriptor }
	b, err := os.ReadFile(filepath.Join(input, "index.json"))
	if err != nil {
		return err
	}
	if err = json.Unmarshal(b, &index); err != nil || len(index.Manifests) == 0 || index.Manifests[0].MediaType != ociManifest {
		return fmt.Errorf("index %s", b)
	}
	var m struct {
		Config descriptor
		Layers []descriptor
	}
	if b, err = os.ReadFile(filepath.Join(input, filepath.FromSlash(blobName(index.Manifests[0].Digest)))); err != nil {
		return err
	}
	json.Unmarshal(b, &m)
	for _, d := range append([]descriptor{m.Config}, m.Layers...) {
		if _, err = os.Stat(filepath.Join(input, filepath.FromSlash(blobName(d.Digest)))); err != nil {
			return err
		}
	}
	return nil
}

// TestScanExport gives Trivy exports in the forms Docker writes them: a
// Docker archive, both formats (Docker 25 and later), and the containerd
// image store's index of every platform, with attestations and only the
// local platform's blobs, with and without manifest.json.
func TestScanExport(t *testing.T) {
	amd, arm := newPlatformImage("amd64"), newPlatformImage("arm64")
	attestation := []byte(`{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"digest":"sha256:00"},"layers":[]}`)
	index, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": ociIndex, "manifests": []map[string]any{
		{"mediaType": ociManifest, "digest": digestOf(attestation), "platform": map[string]string{"os": "unknown", "architecture": "unknown"}, "annotations": map[string]string{"vnd.docker.reference.type": "attestation-manifest"}},
		{"mediaType": ociManifest, "digest": digestOf(arm.manifest), "platform": map[string]string{"os": "linux", "architecture": "arm64"}},
		{"mediaType": ociManifest, "digest": digestOf(amd.manifest), "platform": map[string]string{"os": "linux", "architecture": "amd64"}},
	}})
	containerdID := digestOf(index)
	top, _ := json.Marshal(map[string]any{"schemaVersion": 2, "manifests": []map[string]any{{"mediaType": ociIndex, "digest": containerdID, "annotations": map[string]string{"io.containerd.image.name": "docker.io/netbirdio/netbird-server:latest"}}}})
	layout := []byte(`{"imageLayoutVersion":"1.0.0"}`)
	// Only the local platform's blobs, and the manifests of the others.
	containerdBlobs := append(amd.blobs(), [2]any{blobName(containerdID), index}, [2]any{blobName(digestOf(attestation)), attestation}, [2]any{blobName(digestOf(arm.manifest)), arm.manifest})
	both, _ := json.Marshal([]map[string]any{arm.entry("netbirdio/netbird-server:latest"), amd.entry("netbirdio/netbird-server:latest")})
	one, _ := json.Marshal([]map[string]any{amd.entry("example/app:1")})
	single, _ := json.Marshal(map[string]any{"schemaVersion": 2, "manifests": []map[string]any{{"mediaType": ociManifest, "digest": digestOf(amd.manifest)}}})

	cases := []struct {
		name, id string
		entries  [][2]any
		// rejectTar makes the scanner fail on a Docker archive, as Trivy
		// did on netbird-server's export.
		rejectTar bool
		want      string // tar (the export), docker (one image of several), layout
		scans     int
	}{
		{name: "docker archive", id: digestOf(amd.config), entries: append([][2]any{{"manifest.json", one}}, amd.blobs()...), want: "tar", scans: 1},
		{name: "docker 25", id: digestOf(amd.config), entries: append([][2]any{{"manifest.json", one}, {"index.json", single}, {"oci-layout", layout}}, amd.blobs()...), want: "tar", scans: 1},
		{name: "containerd with manifest.json", id: containerdID, entries: append([][2]any{{"manifest.json", both}, {"index.json", top}, {"oci-layout", layout}}, containerdBlobs...), want: "docker", scans: 1},
		{name: "containerd layout only", id: containerdID, entries: append([][2]any{{"index.json", top}, {"oci-layout", layout}}, containerdBlobs...), want: "layout", scans: 1},
		{name: "docker archive Trivy cannot read", id: containerdID, entries: append([][2]any{{"manifest.json", one}, {"index.json", top}, {"oci-layout", layout}}, containerdBlobs...), rejectTar: true, want: "layout", scans: 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			archive := filepath.Join(t.TempDir(), "image.tar")
			writeTar(t, archive, c.entries)
			var inputs []string
			err := ScanExport(archive, c.id, "linux/amd64", func(input string) error {
				inputs = append(inputs, input)
				if st, _ := os.Stat(input); c.rejectTar && !st.IsDir() {
					return errors.New("unable to open as an OCI Image")
				}
				if err := trivyReads(input); err != nil {
					return err
				}
				// The image scanned is the local platform's.
				if st, _ := os.Stat(input); st.IsDir() {
					b, _ := os.ReadFile(filepath.Join(input, "index.json"))
					if !strings.Contains(string(b), digestOf(amd.manifest)) {
						return fmt.Errorf("layout index %s", b)
					}
				} else if x, _ := readExport(input); !strings.Contains(x.manifest[0].Config, hexOf(digestOf(amd.config))) {
					return fmt.Errorf("docker manifest %+v", x.manifest)
				}
				return nil
			})
			if err != nil || len(inputs) != c.scans {
				t.Fatalf("%v %q", err, inputs)
			}
			last := inputs[len(inputs)-1]
			got := "tar"
			if last != archive {
				got = "docker"
				if strings.HasSuffix(last, ".layout") {
					got = "layout"
				}
			}
			if got != c.want {
				t.Fatalf("scanned %s, want %s", got, c.want)
			}
			// What was written for Trivy is removed again.
			if last != archive {
				if _, err := os.Stat(last); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("%s left behind", last)
				}
			}
		})
	}

	// Neither format goes to Trivy as it is, to say what it makes of it;
	// a layout without the platform's blobs is refused.
	archive := filepath.Join(t.TempDir(), "image.tar")
	writeTar(t, archive, [][2]any{{"hello.txt", []byte("hi")}})
	var given string
	if err := ScanExport(archive, "sha256:1", "linux/amd64", func(input string) error { given = input; return nil }); err != nil || given != archive {
		t.Fatal(err, given)
	}
	writeTar(t, archive, append([][2]any{{"index.json", top}, {"oci-layout", layout}}, containerdBlobs...))
	if err := ScanExport(archive, containerdID, "linux/s390x", func(string) error { return nil }); err == nil || !strings.Contains(err.Error(), "no complete image manifest for linux/s390x") {
		t.Fatal(err)
	}

	// netbird-server's export: the containerd image store exports the whole
	// index (attestation, arm64, amd64), starts streaming, then fails on the
	// arm64 blobs it never pulled and appends its error. That is said, not
	// given to Trivy, which could only say it is neither format.
	var full bytes.Buffer
	tw := tar.NewWriter(&full)
	for _, e := range append([][2]any{{"index.json", top}, {"oci-layout", layout}}, containerdBlobs...) {
		b := e[1].([]byte)
		tw.WriteHeader(&tar.Header{Name: e[0].(string), Mode: 0o644, Size: int64(len(b)), Typeflag: tar.TypeReg})
		tw.Write(b)
	}
	tw.Flush()
	missing := "content digest " + digestOf(arm.config) + ": not found"
	cut := append(full.Bytes()[:full.Len()-200], []byte(`{"errorDetail":{"message":"`+missing+`"},"error":"`+missing+`"}`+"\r\n")...)
	broken := map[string][]byte{
		"truncated with Docker's error": cut,
		"empty":                         {},
		"truncated":                     full.Bytes()[:full.Len()-200],
	}
	want := map[string]string{
		"truncated with Docker's error": "Docker could not export the image: " + missing,
		"empty":                         "The image export is empty",
		"truncated":                     "The image export is truncated or not a tar archive",
	}
	for name, b := range broken {
		os.WriteFile(archive, b, 0o600)
		scanned := false
		if err := ScanExport(archive, containerdID, "linux/amd64", func(string) error { scanned = true; return nil }); err == nil || scanned || !strings.HasPrefix(err.Error(), want[name]) {
			t.Fatalf("%s: %v (scanned %v)", name, err, scanned)
		}
	}
}

// TestTrivyError keeps every error Trivy lists, one per source it tried, not
// only the last.
func TestTrivyError(t *testing.T) {
	stderr := "2026-11-01T10:00:00Z\tWARN\tsomething minor\n" +
		"2026-11-01T10:00:01Z\tFATAL\tFatal error\trun error: image scan error: unable to initialize a scan service: unable to open archive: 2 errors occurred:\n" +
		"\t* unable to open /work/image.tar as a Docker image: archive/tar: invalid tar header\n" +
		"\t* unable to open /work/image.tar as an OCI Image: stat /work/image.tar/index.json: not a directory\n\n"
	got := trivyError(stderr)
	if got != "run error: image scan error: unable to initialize a scan service: unable to open archive: 2 errors occurred: "+
		"* unable to open /work/image.tar as a Docker image: archive/tar: invalid tar header "+
		"* unable to open /work/image.tar as an OCI Image: stat /work/image.tar/index.json: not a directory" {
		t.Fatalf("%q", got)
	}
	if got = trivyError("plain failure\n"); got != "plain failure" {
		t.Fatalf("%q", got)
	}
}
