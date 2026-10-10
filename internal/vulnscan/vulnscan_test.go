package vulnscan

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseTrivy(t *testing.T) {
	raw, err := os.ReadFile("testdata/trivy-debian.json")
	if err != nil {
		t.Fatal(err)
	}
	r, err := ParseTrivy(raw)
	if err != nil {
		t.Fatal(err)
	}
	if r.Scanner != "trivy" || r.Adapter != TrivyAdapter || r.OS != "debian 12.1" || r.Coverage != "supported" || r.Packages != 2 || !slices.Equal(r.Ecosystems, []string{"debian"}) {
		t.Fatalf("report %+v", r)
	}
	// The GitHub alias of CVE-2023-5363 merged into it.
	if len(r.Findings) != 3 {
		t.Fatalf("findings %+v", r.Findings)
	}
	byID := map[string]Finding{}
	for _, f := range r.Findings {
		byID[f.Advisory] = f
	}
	cve := byID["CVE-2023-5363"]
	if cve.Package != "libssl3" || cve.Fixed != "3.0.11-1~deb12u2" || cve.Source != "Debian Security Tracker" || !slices.Equal(cve.Aliases, []string{"DSA-5532-1", "GHSA-xxxx-yyyy-zzzz"}) || cve.Score == 0 {
		t.Fatalf("CVE-2023-5363 %+v", cve)
	}
	temp := byID["TEMP-0841856-B18BAF"]
	if temp.Status != "affected" || temp.Fixed != "" || !Provisional(temp.Advisory) {
		t.Fatalf("TEMP %+v", temp)
	}

	// End of support, unsupported systems and language-only reports.
	var doc map[string]any
	json.Unmarshal(raw, &doc)
	doc["Metadata"].(map[string]any)["OS"].(map[string]any)["EOSL"] = true
	b, _ := json.Marshal(doc)
	if r, _ = ParseTrivy(b); r.Coverage != "eosl" || !strings.Contains(r.Notes[0], "end of support") {
		t.Fatalf("eosl %+v", r)
	}
	if r, _ = ParseTrivy([]byte(`{"Trivy":{"Version":"0.74.0"},"Metadata":{"OS":{"Family":"gentoo","Name":"2.17"}},"Results":[]}`)); r.Coverage != "unsupported" || !strings.Contains(r.Notes[0], "gentoo") {
		t.Fatalf("unsupported os %+v", r)
	}
	if r, _ = ParseTrivy([]byte(`{"Metadata":{},"Results":[]}`)); r.Coverage != "unsupported" {
		t.Fatalf("empty %+v", r)
	}
	if r, _ = ParseTrivy([]byte(`{"Metadata":{},"Results":[{"Class":"lang-pkgs","Type":"npm","Packages":[{}]}]}`)); r.Coverage != "supported" || !strings.Contains(r.Notes[0], "only language packages") {
		t.Fatalf("lang %+v", r)
	}
	if _, err = ParseTrivy([]byte("not json")); err == nil {
		t.Fatal("bad report accepted")
	}
}

func TestKeyAndNormalize(t *testing.T) {
	for _, c := range [][3]string{
		{"GHSA-2234-5678-9cfg", "CVE-2024-1234", "CVE-2024-1234"},
		{"DSA-1-1", "GHSA-2234-5678-9cfg", "GHSA-2234-5678-9cfg"},
		{"TEMP-1", "", "TEMP-1"},
	} {
		aliases := []string{}
		if c[1] != "" {
			aliases = append(aliases, c[1])
		}
		if got := Key(c[0], aliases); got != c[2] {
			t.Fatalf("Key(%s, %s) = %s", c[0], c[1], got)
		}
	}
	out := Normalize([]Finding{
		{Advisory: "GHSA-2234-5678-9cfg", Aliases: []string{"CVE-2024-1234"}, Package: "lodash", Installed: "4.17.20", Severity: "MEDIUM"},
		{Advisory: "CVE-2024-1234", Package: "lodash", Installed: "4.17.20", Fixed: "4.17.21", Severity: "HIGH", Score: 7.5},
		{Advisory: "CVE-2024-1234", Package: "lodash", Installed: "4.17.15"},
	})
	if len(out) != 2 || out[0].Advisory != "CVE-2024-1234" || out[0].Fixed != "4.17.21" || out[0].Severity != "HIGH" || out[0].Score != 7.5 || !slices.Equal(out[0].Aliases, []string{"GHSA-2234-5678-9cfg"}) {
		t.Fatalf("normalized %+v", out)
	}
}

func dbArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(content)), Typeflag: tar.TypeReg})
		tw.Write([]byte(content))
	}
	tw.Close()
	gz.Close()
	return b.Bytes()
}

func TestImportDB(t *testing.T) {
	trivy := &Trivy{CacheDir: t.TempDir()}
	if err := trivy.ImportDB(bytes.NewReader([]byte("not an archive"))); err == nil {
		t.Fatal("garbage accepted")
	}
	if err := trivy.ImportDB(bytes.NewReader(dbArchive(t, map[string]string{"trivy.db": "x"}))); err == nil || !strings.Contains(err.Error(), "metadata.json") {
		t.Fatalf("archive without metadata: %v", err)
	}
	if err := trivy.ImportDB(bytes.NewReader(dbArchive(t, map[string]string{"trivy.db": "x", "metadata.json": `{"nope":1}`}))); err == nil {
		t.Fatal("bad metadata accepted")
	}
	if err := trivy.ImportDB(bytes.NewReader(dbArchive(t, map[string]string{"trivy.db": "database", "metadata.json": `{"Version":2,"UpdatedAt":"2026-10-01T00:00:00Z","NextUpdate":"2026-10-02T00:00:00Z"}`}))); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(trivy.CacheDir, "db", "trivy.db")); string(b) != "database" {
		t.Fatalf("trivy.db %q", b)
	}
	var meta map[string]any
	b, _ := os.ReadFile(filepath.Join(trivy.CacheDir, "db", "metadata.json"))
	if json.Unmarshal(b, &meta) != nil || meta["DownloadedAt"] == nil || meta["UpdatedAt"] != "2026-10-01T00:00:00Z" {
		t.Fatalf("metadata %s", b)
	}
}

// imageArchive builds a docker save archive of one layer.
func imageArchive(t *testing.T, files map[string]string, tag string) []byte {
	t.Helper()
	var layer bytes.Buffer
	tw := tar.NewWriter(&layer)
	for name, content := range files {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(content)), Typeflag: tar.TypeReg})
		tw.Write([]byte(content))
	}
	tw.Close()
	sum := sha256.Sum256(layer.Bytes())
	config, _ := json.Marshal(map[string]any{"architecture": "amd64", "os": "linux", "config": map[string]any{}, "rootfs": map[string]any{"type": "layers", "diff_ids": []string{"sha256:" + hex.EncodeToString(sum[:])}}})
	configSum := sha256.Sum256(config)
	manifest, _ := json.Marshal([]map[string]any{{"Config": hex.EncodeToString(configSum[:]) + ".json", "RepoTags": []string{tag}, "Layers": []string{"layer.tar"}}})
	var out bytes.Buffer
	tw = tar.NewWriter(&out)
	for name, content := range map[string][]byte{"manifest.json": manifest, hex.EncodeToString(configSum[:]) + ".json": config, "layer.tar": layer.Bytes()} {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(content)), Typeflag: tar.TypeReg})
		tw.Write(content)
	}
	tw.Close()
	return out.Bytes()
}

// TestTrivy runs the adapter against real Trivy and its database. Set
// WMI_TEST_TRIVY to the trivy executable and WMI_TEST_TRIVY_CACHE to a
// cache directory holding the database (trivy image --download-db-only).
func TestTrivy(t *testing.T) {
	binary, cache := os.Getenv("WMI_TEST_TRIVY"), os.Getenv("WMI_TEST_TRIVY_CACHE")
	if binary == "" || cache == "" {
		t.Skip("Set WMI_TEST_TRIVY and WMI_TEST_TRIVY_CACHE")
	}
	if _, err := exec.LookPath(binary); err != nil {
		t.Skip("trivy not found")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	dir := t.TempDir()
	trivy := &Trivy{Binary: binary, CacheDir: cache}
	version, db, err := trivy.Version(ctx)
	if err != nil || version == "" || db == nil || db.UpdatedAt == nil || db.Source != DefaultTrivyRepository {
		t.Fatalf("version %q %+v %v", version, db, err)
	}

	// An Alpine image past its end of support.
	archive := filepath.Join(dir, "image.tar")
	os.WriteFile(archive, imageArchive(t, map[string]string{
		"etc/os-release":       "ID=alpine\nVERSION_ID=3.18.0\n",
		"etc/alpine-release":   "3.18.0\n",
		"lib/apk/db/installed": "C:Q1def=\nP:busybox\nV:1.36.0-r9\nA:x86_64\nS:1\nI:1\nT:bb\nU:https://busybox.net\nL:GPL-2.0\no:busybox\nm:x\nt:1\nc:def\n\n",
	}, "example/app:1"), 0600)
	sbom := filepath.Join(dir, "image.cdx.json")
	if err = trivy.ImageSBOM(ctx, archive, sbom); err != nil {
		t.Fatal(err)
	}
	r, err := trivy.Scan(ctx, sbom)
	if err != nil {
		t.Fatal(err)
	}
	if r.Coverage != "eosl" || r.OS != "alpine 3.18.0" || r.Version != version || r.DB.UpdatedAt == nil || !slices.ContainsFunc(r.Findings, func(f Finding) bool { return f.Advisory == "CVE-2022-48174" && f.Package == "busybox" && f.Fixed != "" }) {
		t.Fatalf("alpine report %+v", r)
	}
	spdx, err := trivy.SPDX(ctx, sbom)
	if err != nil || !bytes.Contains(spdx, []byte(`"spdxVersion": "SPDX-2.3"`)) {
		t.Fatalf("spdx %v %.200s", err, spdx)
	}

	// A Debian root filesystem: vendor backports and advisory IDs.
	root := filepath.Join(dir, "debian")
	os.MkdirAll(filepath.Join(root, "etc"), 0700)
	os.MkdirAll(filepath.Join(root, "var/lib/dpkg"), 0700)
	os.WriteFile(filepath.Join(root, "etc/os-release"), []byte("ID=debian\nVERSION_ID=\"12\"\nVERSION_CODENAME=bookworm\n"), 0600)
	os.WriteFile(filepath.Join(root, "etc/debian_version"), []byte("12.1\n"), 0600)
	os.WriteFile(filepath.Join(root, "var/lib/dpkg/status"), []byte("Package: libssl3\nStatus: install ok installed\nArchitecture: amd64\nSource: openssl\nVersion: 3.0.9-1\nDescription: TLS\n\n"), 0600)
	sbom = filepath.Join(dir, "host.cdx.json")
	if err = trivy.RootfsSBOM(ctx, root, sbom); err != nil {
		t.Fatal(err)
	}
	if r, err = trivy.Scan(ctx, sbom); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(r.Findings, func(f Finding) bool { return f.Advisory == "CVE-2023-5363" })
	if r.Coverage != "supported" || i < 0 || !strings.Contains(r.Findings[i].Fixed, "deb12") || r.Findings[i].Source != "Debian Security Tracker" || !slices.Contains(r.Findings[i].Aliases, "DSA-5532-1") {
		t.Fatalf("debian report %+v", r)
	}

	// No database yet.
	empty := &Trivy{Binary: binary, CacheDir: filepath.Join(dir, "empty")}
	if _, err = empty.Scan(ctx, sbom); !errors.Is(err, ErrNoDB) {
		t.Fatalf("scan without a database: %v", err)
	}
}
