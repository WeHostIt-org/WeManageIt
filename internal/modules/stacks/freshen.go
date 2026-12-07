package stacks

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"
)

// Before a deploy Core asks each service's registry for the digest its tag
// names now, and pulls the services whose cached image is older, so a
// moving tag such as latest deploys its newest image. A cached image that
// is the latest is used as it is, and so is one whose registry cannot be
// reached. Images pinned by digest and built images are never pulled.

// freshness is what a deploy decided for one service's image.
type freshness struct {
	Service, Image string
	// Decision is pull, cached, unreachable, pinned, built, absent (not on
	// the Server: Compose pulls it), undigested (built or loaded on the
	// Server, so the registry cannot vouch for it) or unknown.
	Decision string
	Local    string
	Remote   string
	Problem  string
}

// planFreshness decides, for the services of a deploy, which images to pull.
func planFreshness(ctx context.Context, declared []DeclaredService, only []string, snap imageSnapshot, remote func(ctx context.Context, ref string) (string, error)) []freshness {
	planned := comparePull(declared, only, snap, snap)
	out := make([]freshness, len(planned))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i, p := range planned {
		f := &out[i]
		*f = freshness{Service: p.Service, Image: p.Image}
		switch p.State {
		case "built":
			f.Decision = "built"
			continue
		case "pinned":
			f.Decision = "pinned"
			continue
		case "unknown":
			f.Decision = "unknown"
			continue
		}
		if snap.tagged(p.Image).ID == "" {
			f.Decision = "absent"
			continue
		}
		digests := snap.digests(p.Image)
		if len(digests) == 0 {
			f.Decision = "undigested"
			continue
		}
		f.Local = snap.tagged(p.Image).Digest
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			check, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			digest, err := remote(check, p.Image)
			switch {
			case err != nil:
				f.Decision, f.Problem = "unreachable", err.Error()
			case slices.Contains(digests, digest):
				f.Decision, f.Remote = "cached", digest
			default:
				f.Decision, f.Remote = "pull", digest
			}
		})
	}
	wg.Wait()
	return out
}

// digests are the registry digests of the image a reference names.
func (s imageSnapshot) digests(ref string) []string {
	want := normalTag(ref)
	for _, img := range s.Images {
		if slices.ContainsFunc(img.Tags, func(t string) bool { return normalTag(t) == want }) {
			out := []string{}
			for _, d := range img.Digests {
				if _, digest, ok := strings.Cut(d, "@"); ok {
					out = append(out, digest)
				}
			}
			return out
		}
	}
	return nil
}

// describe is a decision as a deploy log line.
func (f freshness) describe() string {
	switch f.Decision {
	case "pull":
		return fmt.Sprintf("%s: %s has a newer image in its registry (%s → %s); pulling it.", f.Service, f.Image, shortImage(ImageVersion{Digest: f.Local}), shortImage(ImageVersion{Digest: f.Remote}))
	case "cached":
		return fmt.Sprintf("%s: %s is the latest in its registry; using the cached image.", f.Service, f.Image)
	case "unreachable":
		return fmt.Sprintf("%s: could not check %s in its registry (%s); using the cached image.", f.Service, f.Image, f.Problem)
	case "pinned":
		return fmt.Sprintf("%s: %s is pinned by digest; not pulled.", f.Service, f.Image)
	case "built":
		return fmt.Sprintf("%s: builds its image; not pulled.", f.Service)
	case "undigested":
		return fmt.Sprintf("%s: %s on the Server has no registry digest; using it.", f.Service, f.Image)
	case "absent":
		return fmt.Sprintf("%s: %s is not on the Server yet; Compose pulls it.", f.Service, f.Image)
	}
	return fmt.Sprintf("%s: its image is not known before deploying; Compose pulls it only if it is missing.", f.Service)
}

// freshen checks a deploy's images and pulls the newer ones first. It never
// fails the deploy: whatever it cannot check or pull is deployed from the
// cached image. Deploys from the images on the Server (local: Recreate,
// rollbacks) and those that pull every image anyway are left alone.
func (m *Module) freshen(ctx context.Context, raw json.RawMessage, out io.Writer) {
	if m.RemoteDigest == nil {
		return
	}
	var in execution
	if json.Unmarshal(raw, &in) != nil || in.Action != "deploy" || in.Environment.ID == "" || !projectName.MatchString(in.Name) {
		return
	}
	// A Stack command (its own deploy script) pulls what it needs itself.
	if in.Options != nil && (in.Options.Pull || in.Options.Local || in.Options.Run != "") {
		return
	}
	var only []string
	if in.Options != nil {
		only = in.Options.Services
	}
	snap, err := m.readImages(ctx, in.Environment.ID, in.Name)
	if err != nil {
		fmt.Fprintf(out, "Could not read the images on the Server (%v); deploying with the cached images.\n", err)
		return
	}
	fmt.Fprintln(out, "Checking each image's registry for a newer image.")
	plan := planFreshness(ctx, DeclaredServices(in.Definition), only, snap, func(ctx context.Context, ref string) (string, error) {
		return m.RemoteDigest(ctx, in.Environment.ID, ref)
	})
	pull := []string{}
	for _, f := range plan {
		fmt.Fprintln(out, f.describe())
		if f.Decision == "pull" {
			pull = append(pull, f.Service)
		}
	}
	if len(pull) == 0 {
		return
	}
	step := in
	opts := ExecutionOptions{}
	if in.Options != nil {
		opts = *in.Options
	}
	opts.Pull, opts.Services = true, pull
	step.Action, step.Options = "pull", &opts
	b, err := json.Marshal(step)
	if err == nil {
		err = m.execute(ctx, b, out)
	}
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		fmt.Fprintf(out, "Could not pull %s (%v); deploying with the cached images.\n", strings.Join(pull, ", "), err)
		return
	}
	fmt.Fprintf(out, "Pulled the newer images of %s.\n", strings.Join(pull, ", "))
}
