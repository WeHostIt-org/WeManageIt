// Package secretref resolves bao:// references: secrets kept in OpenBao
// (or HashiCorp Vault) KV version 2 that Shared Values, Stack env, Action
// and Procedure inputs, plugin settings and connection resources name
// instead of holding a value. A reference is bao://<mount>/<path>#<key>
// and always reads the default OpenBao backend (secret_backends, owned by
// the connresources module): the managed OpenBao add-on, the backend an
// administrator marked as default, or the only OpenBao or Vault backend.
//
// Values are fetched when a deploy or run is prepared and never stored:
// they belong only in sealed execution payloads and the target's
// environment, like Shared Value secrets. Reads fail closed and name the
// backend and the reason. See docs/design/openbao.md.
package secretref

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Prefix starts every reference to OpenBao or Vault. Those to a cloud's
// backend are in cloud.go.
const Prefix = "bao://"

// DefaultKey is the key read when a reference names none.
const DefaultKey = "value"

// Ref is a parsed reference. For a cloud's backend Mount is its name, Path
// the secret's and Key a field, or empty for all of it.
type Ref struct {
	// Kind is azure or aws, and empty for OpenBao and Vault.
	Kind  string `json:"kind,omitempty"`
	Mount string `json:"mount"`
	Path  string `json:"path"`
	Key   string `json:"key"`
}

var (
	mountRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	partRe  = regexp.MustCompile(`^[A-Za-z0-9_.@+=-]{1,128}$`)
	keyRe   = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
)

// Is reports whether s is meant as a reference (it may still be malformed).
func Is(s string) bool {
	s = strings.TrimSpace(s)
	return strings.HasPrefix(s, Prefix) || strings.HasPrefix(s, SchemeOf(Azure)) || strings.HasPrefix(s, SchemeOf(AWS))
}

// Parse reads a reference. The mount and each path segment are letters,
// digits and _ . @ + = -; the key letters, digits and _ . -.
func Parse(s string) (Ref, error) {
	for _, kind := range []string{Azure, AWS} {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(s), SchemeOf(kind)); ok {
			return parseCloud(kind, rest)
		}
	}
	rest, ok := strings.CutPrefix(strings.TrimSpace(s), Prefix)
	if !ok {
		return Ref{}, errors.New("A reference starts with bao://, azurekv:// or awssm://")
	}
	if len(rest) > 512 {
		return Ref{}, errors.New("Keep references under 512 characters")
	}
	location, key, hasKey := strings.Cut(rest, "#")
	if !hasKey || key == "" {
		key = DefaultKey
	}
	mount, path, _ := strings.Cut(location, "/")
	if !mountRe.MatchString(mount) {
		return Ref{}, fmt.Errorf("Write the reference as bao://<mount>/<path>#<key>, such as bao://secret/web/db#password")
	}
	path = strings.Trim(path, "/")
	if path == "" {
		return Ref{}, errors.New("Name the secret's path after the mount, such as bao://secret/web/db")
	}
	for _, part := range strings.Split(path, "/") {
		if !partRe.MatchString(part) || part == "." || part == ".." {
			return Ref{}, fmt.Errorf("%q is not a valid path segment", part)
		}
	}
	if !keyRe.MatchString(key) {
		return Ref{}, fmt.Errorf("%q is not a valid key", key)
	}
	return Ref{Mount: mount, Path: path, Key: key}, nil
}

// String is the canonical reference.
func (r Ref) String() string {
	s := SchemeOf(r.Kind) + r.Mount + "/" + r.Path
	if r.Kind != "" && r.Key == "" {
		return s
	}
	return s + "#" + r.Key
}

// Backend is the name of the backend it reads, empty for the default one.
func (r Ref) Backend() string {
	if r.Kind == "" {
		return ""
	}
	return r.Mount
}

// Location is <mount>/<path>, which workspace path prefixes match.
func (r Ref) Location() string { return r.Mount + "/" + r.Path }

// Error is a failed read: the backend, why, and whether retrying may help.
type Error struct {
	Backend string
	// Label is what kind of backend it is, OpenBao when empty.
	Label  string
	Reason string
	// Sealed is set when the backend answered that it is sealed.
	Sealed bool
	// Temporary errors (unreachable, HTTP 5xx) are retried.
	Temporary bool
	// Managed is set for the OpenBao add-on, whose page can unseal it.
	Managed bool
}

func (e *Error) Error() string {
	if e.Sealed {
		if e.Managed {
			return fmt.Sprintf("OpenBao (%s) is sealed; unseal it in Core add-ons › OpenBao", e.Backend)
		}
		return fmt.Sprintf("OpenBao (%s) is sealed; unseal it on its server", e.Backend)
	}
	label := e.Label
	if label == "" {
		label = "OpenBao"
	}
	return fmt.Sprintf("%s (%s): %s", label, e.Backend, e.Reason)
}

// Sealed reports whether err is a sealed backend.
func Sealed(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Sealed
}
