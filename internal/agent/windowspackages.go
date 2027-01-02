package agent

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"io"
	"runtime"

	"wemanageit/internal/agentprotocol"
)

// windowsPackages is packages on Windows, which has no package databases:
// the same archive with one file that says what is installed.
func (c *Client) windowsPackages(ctx context.Context, out io.Writer) error {
	if c.config.HostRoot == "" {
		return errors.New("Host access is not enabled on this computer. Turn on the agent option Host Management")
	}
	programs := c.shares(agentprotocol.SharePackages)
	r, err := c.readWindows(ctx, programs, false)
	if err != nil {
		return err
	}
	w := r.Windows
	body, err := json.Marshal(agentprotocol.WindowsPackages{Edition: w.Edition, Release: w.Release, Build: w.Build, Revision: w.Revision, Server: w.Server, Core: w.Core,
		Arch: runtime.GOARCH, Withheld: !programs, Programs: append([]agentprotocol.DevicePackage{}, r.Packages[:min(len(r.Packages), agentprotocol.MaxDevicePackages)]...)})
	if err != nil {
		return err
	}
	tw := tar.NewWriter(out)
	if err = tw.WriteHeader(&tar.Header{Name: agentprotocol.WindowsPackagesFile, Mode: 0o600, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	if _, err = tw.Write(body); err != nil {
		return err
	}
	return tw.Close()
}
