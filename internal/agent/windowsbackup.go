package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Backups on Windows (docs/WINDOWS.md): restic reads the files from a shadow
// copy, so those that programs hold open are saved too. Windows has no
// package manager that gives a service restic, so the agent fetches one
// release, whose checksum is part of the agent.
const (
	windowsResticVersion = "0.18.1"
	windowsResticSum     = "0c1a713440578cb400d2e76208feb24f1b339426b075a21f73b6b2132692515d"
	windowsResticURL     = "https://github.com/restic/restic/releases/download/v" + windowsResticVersion + "/restic_" + windowsResticVersion + "_windows_amd64.zip"
	windowsResticMax     = 64 << 20
)

// resticSource is where a Windows agent gets restic; tests set it.
type resticSource struct{ url, sum, dir string }

var resticFetch sync.Mutex

// fetchRestic puts restic.exe next to the agent, or returns the one there.
func (c *Client) fetchRestic(ctx context.Context) (string, error) {
	from := c.resticFrom
	if from.url == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		from = resticSource{windowsResticURL, windowsResticSum, filepath.Dir(exe)}
	}
	resticFetch.Lock()
	defer resticFetch.Unlock()
	target := filepath.Join(from.dir, "restic.exe")
	if info, err := os.Stat(target); err == nil && info.Mode().IsRegular() {
		return target, nil
	}
	fail := func(err error) (string, error) {
		return "", fmt.Errorf("restic is not on this computer and could not be downloaded from github.com: %w. Put restic.exe 0.17 or later in %s", err, from.dir)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", from.url, nil)
	if err != nil {
		return fail(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return fail(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fail(fmt.Errorf("HTTP %d", res.StatusCode))
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, windowsResticMax))
	if err != nil {
		return fail(err)
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != from.sum {
		return fail(errors.New("its checksum is not the one this agent expects"))
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return fail(err)
	}
	for _, f := range z.File {
		if !strings.HasSuffix(f.Name, ".exe") {
			continue
		}
		if err := writeProgram(f, target); err != nil {
			return fail(err)
		}
		return target, nil
	}
	return fail(errors.New("the download has no program in it"))
}

// writeProgram unpacks f next to target and then puts it in place, so a
// half-written program never runs.
func writeProgram(f *zip.File, target string) error {
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := os.CreateTemp(filepath.Dir(target), "restic-*.part")
	if err != nil {
		return err
	}
	_, err = io.Copy(w, io.LimitReader(r, 4*windowsResticMax))
	if e := w.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Chmod(w.Name(), 0o755)
	}
	if err == nil {
		err = os.Rename(w.Name(), target)
	}
	if err != nil {
		os.Remove(w.Name())
	}
	return err
}

// shadowArgs are restic's arguments for folders on Windows: a shadow copy of
// their drives, and without what Windows makes anew by itself. restic makes
// shadow copies only as a program of the computer's own kind.
func (c *Client) shadowArgs(paths []string) []string {
	if !c.windows() {
		return nil
	}
	args := []string{}
	if runtime.GOARCH == "amd64" {
		args = append(args, "--use-fs-snapshot")
	}
	for _, p := range paths {
		if k := hostKey(p); len(k) == 3 && driveLetter(k) {
			for _, name := range []string{"pagefile.sys", "hiberfil.sys", "swapfile.sys", "System Volume Information", "$RECYCLE.BIN"} {
				args = append(args, "--iexclude", k[:2]+`\`+name)
			}
		}
	}
	return args
}

// noShadow is what restic says when Windows gave it no shadow copy; it then
// reads the files themselves.
const noShadow = "failed to create snapshot for"

// windowsPath is where restic's name for a file of a Windows drive, such as
// /C/Data, is on this computer.
func windowsPath(p string) string {
	if len(p) >= 2 && p[0] == '/' && p[1]|0x20 >= 'a' && p[1]|0x20 <= 'z' && (len(p) == 2 || p[2] == '/') {
		return p[1:2] + `:\` + strings.ReplaceAll(strings.TrimPrefix(p[2:], "/"), "/", `\`)
	}
	return p
}
