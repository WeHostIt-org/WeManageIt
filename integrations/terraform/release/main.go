// Command release writes a provider release as the Terraform and OpenTofu
// registries expect it: an archive per platform, the manifest and
// SHA256SUMS. Sign SHA256SUMS afterwards with the publisher's own key:
//
//	go run ./release -version 0.2.0 -out dist
//	gpg --detach-sign dist/terraform-provider-wemanageit_0.2.0_SHA256SUMS
package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const name = "terraform-provider-wemanageit"

var platforms = []string{"darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64", "windows_amd64", "windows_arm64"}

func main() {
	version := flag.String("version", "", "the version, without v")
	out := flag.String("out", "dist", "an empty or new directory")
	flag.Parse()
	if err := release(*version, *out, build); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// build compiles the provider for a platform.
func build(version, platform, path string) error {
	system, arch, _ := strings.Cut(platform, "_")
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w -X main.version="+version, "-o", path, ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+system, "GOARCH="+arch)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func release(version, dir string, build func(version, platform, path string) error) error {
	if !regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`).MatchString(version) {
		return errors.New("give a version such as 0.2.0")
	}
	if list, err := os.ReadDir(dir); err == nil && len(list) > 0 {
		return errors.New(dir + " is not empty")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	prefix := name + "_" + version
	sums := map[string]string{}
	for _, p := range platforms {
		binary := name + "_v" + version
		if strings.HasPrefix(p, "windows") {
			binary += ".exe"
		}
		path := filepath.Join(dir, binary)
		if err := build(version, p, path); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		archive := prefix + "_" + p + ".zip"
		if err := pack(path, filepath.Join(dir, archive)); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		sums[archive] = ""
	}
	manifest := prefix + "_manifest.json"
	if err := os.WriteFile(filepath.Join(dir, manifest), []byte("{\n  \"version\": 1,\n  \"metadata\": {\"protocol_versions\": [\"6.0\"]}\n}\n"), 0644); err != nil {
		return err
	}
	sums[manifest] = ""
	names := []string{}
	for n := range sums {
		names = append(names, n)
	}
	sort.Strings(names)
	var list strings.Builder
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		fmt.Fprintf(&list, "%s  %s\n", hex.EncodeToString(sum[:]), n)
	}
	return os.WriteFile(filepath.Join(dir, prefix+"_SHA256SUMS"), []byte(list.String()), 0644)
}

// pack puts one executable into an archive that is the same every time.
func pack(path, archive string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	f, err := os.Create(archive)
	if err != nil {
		return err
	}
	z := zip.NewWriter(f)
	h := &zip.FileHeader{Name: filepath.Base(path), Method: zip.Deflate, Modified: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)}
	h.SetMode(0755)
	w, err := z.CreateHeader(h)
	if err == nil {
		_, err = w.Write(b)
	}
	return errors.Join(err, z.Close(), f.Close())
}
