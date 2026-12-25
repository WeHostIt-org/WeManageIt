package registries

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// ErrMissing is Content's answer for what a registry does not have.
var ErrMissing = errors.New("The registry does not have it")

var (
	contentDigest = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	contentTag    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)
)

// Content reads a manifest (by tag or digest), a blob (by digest) or the
// list of what refers to a digest from an image's repository, at most limit
// bytes. What is asked for by digest is checked against it.
func (m *Module) Content(ctx context.Context, environmentID, image, kind, ref string, limit int64) ([]byte, error) {
	if !contentDigest.MatchString(ref) && (kind != "manifests" || !contentTag.MatchString(ref)) {
		return nil, errors.New("Invalid reference in a registry")
	}
	if kind != "manifests" && kind != "blobs" && kind != "referrers" {
		return nil, errors.New("Unknown registry content")
	}
	host, repo, _, err := splitReference(image)
	if err != nil {
		return nil, err
	}
	c, err := m.credentialFor(ctx, orAny(environmentID), host)
	if err != nil {
		return nil, err
	}
	s := m.session(c)
	accept := manifestTypes
	if kind == "blobs" {
		accept = "application/octet-stream"
	}
	res, err := s.request(ctx, "GET", "/v2/"+repo+"/"+kind+"/"+ref, "repository:"+repo+":pull", accept)
	if err != nil {
		return nil, err
	}
	if kind == "blobs" && res.StatusCode >= 300 && res.StatusCode < 400 {
		// Many registries keep blobs in a storage service. It gets no
		// credentials, must be public, and its answer is checked below.
		res.Body.Close()
		next, err := url.Parse(res.Header.Get("Location"))
		if err != nil || next.Scheme != "https" || next.User != nil {
			return nil, fmt.Errorf("%s returned an invalid address", c.Address)
		}
		req, err := http.NewRequestWithContext(ctx, "GET", next.String(), nil)
		if err != nil {
			return nil, fmt.Errorf("%s returned an invalid address", c.Address)
		}
		if res, err = m.client("", true).Do(req); err != nil {
			return nil, fmt.Errorf("Cannot reach the storage of %s", c.Address)
		}
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound || (kind == "referrers" && res.StatusCode == http.StatusMethodNotAllowed) {
		return nil, ErrMissing
	}
	if res.StatusCode != 200 {
		return nil, statusError(c, res)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("Cannot reach %s", c.Address)
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s returned more than WeManageIt reads", c.Address)
	}
	if sum := sha256.Sum256(b); kind != "referrers" && strings.HasPrefix(ref, "sha256:") && ref != "sha256:"+hex.EncodeToString(sum[:]) {
		return nil, fmt.Errorf("%s returned other content than was asked for", c.Address)
	}
	return b, nil
}
