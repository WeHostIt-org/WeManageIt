package flows

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/modules/git"
	"wemanageit/internal/probe"
)

// ReadRepository fetches a branch of an HTTPS repository and hands its
// files to read. The address is a workspace member's, so git reaches only
// that host, and private addresses only when private (an instance
// administrator saved it) or the host is one Flows may reach.
func (m *Module) ReadRepository(ctx context.Context, address, branch, user, token string, private bool, read func(*git.Tree) error) error {
	remote, err := parseGitRemote(address)
	switch {
	case err != nil:
		return err
	case remote.ssh:
		return errors.New("Use the repository's https:// address")
	case !git.ValidBranch(branch):
		return errors.New("Give the branch's name")
	case strings.ContainsAny(user+token, "\r\n") || strings.Contains(user, ":"):
		return errors.New("Git cannot send that user or token")
	}
	private = private || slices.Contains(m.settings(ctx).PrivateHosts, remote.host)
	p, err := startGitProxy(ctx, remote.address(), probe.GuardedDialer(private, 15*time.Second).DialContext)
	if err != nil {
		return err
	}
	defer p.Close()
	s := gitSession{errs: p.errs}
	t, err := git.OpenTree(ctx, git.Repo{URL: remote.httpsURL.String(), Branch: branch}, git.Credential{CA: gitTestCA, Username: user, Token: token, Proxy: p.URL()}, "")
	if err != nil {
		return s.explain(err)
	}
	defer t.Close()
	return read(t)
}
