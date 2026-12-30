package tenancy

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/imageref"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy/workload"
)

// Image pulls of a tenant (docs/TENANCY.md, "Registries and image pulls").
// A tenant's own request never pulls: the workload policy, in Core and in
// the agent, refuses it. Core pulls for the tenant instead, before it
// creates the container or deploys the Stack, and only an image that
// matches the tenant's list, which the platform sets and which starts
// empty. No credential goes with it: the platform's registries never serve
// a tenant. What was pulled is then checked like any image on the server.

// ErrNoImage is an image that is not on the server.
var ErrNoImage = errors.New("The image is not on the server")

// maxRegistries is the most patterns a tenant's list has.
const maxRegistries = 50

const (
	pullTimeout = 10 * time.Minute
	// pullsAnHour is how many images Core pulls for one tenant in an hour:
	// images fill a disk that others may share.
	pullsAnHour = 30
)

var errPullsBusy = errors.New("Another image pull of your tenant runs on this server. Try again when it has finished")
var errPullsMany = errors.New("Your tenant pulled " + strconv.Itoa(pullsAnHour) + " images in the last hour. Try again later")

// cleanRegistries checks a list of patterns, such as docker.io/library/*
// or ghcr.io/acme/*. A registry named without a path means everything in
// it. A pattern always names its registry in full, so none reaches an
// internal address by accident.
func cleanRegistries(in []string) ([]string, string) {
	out := []string{}
	for _, s := range in {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" {
			continue
		}
		host, rest, named := strings.Cut(s, "/")
		if len(s) > 255 || strings.ContainsAny(s, " \t\r\n@\\'\"`$") || strings.Contains(host, "*") ||
			(host != "localhost" && !strings.ContainsAny(host, ".:")) {
			return nil, "Write each registry as a host with an optional path, such as docker.io/library/* or ghcr.io/acme/*"
		}
		if !named || rest == "" {
			s = host + "/*"
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if len(out) > maxRegistries {
		return nil, "Allow at most " + strconv.Itoa(maxRegistries) + " registries"
	}
	return out, ""
}

// pullRegistries is tenant t's list.
func (m *Module) pullRegistries(ctx context.Context, t tenant.ID) ([]string, error) {
	l, err := reach(ctx, m.DB, t)
	return l.PullRegistries, err
}

// mayPull reports whether an image matches the list.
func mayPull(list []string, image string) bool {
	if !imageref.Valid(image) {
		return false
	}
	name, _, _ := imageref.Split(image)
	return slices.ContainsFunc(list, func(p string) bool { return imageref.Match(p, name) })
}

// pulling lets one pull run at a time for a tenant on a server.
var pulling sync.Map

// ensureImages pulls those of images that are not on server and that t may
// pull. With refresh it also asks again for the ones already there, whose
// tags may have moved. An image it does not pull is left to the policy,
// which refuses what is not on the server.
func (m *Module) ensureImages(ctx context.Context, actor string, t tenant.ID, server string, images []string, refresh bool) error {
	if m.ImageDigests == nil || m.PullImage == nil || len(images) == 0 {
		return nil
	}
	list, err := m.pullRegistries(ctx, t)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return nil
	}
	key := t.String() + "/" + server
	if _, busy := pulling.LoadOrStore(key, true); busy {
		return errPullsBusy
	}
	defer pulling.Delete(key)
	ctx, cancel := context.WithTimeout(tenant.AsPlatform(ctx), pullTimeout)
	defer cancel()
	for _, image := range slices.Compact(slices.Sorted(slices.Values(images))) {
		_, err := m.ImageDigests(ctx, server, image)
		missing := errors.Is(err, ErrNoImage)
		if err != nil && !missing {
			return errNoAgent
		}
		_, _, digest := imageref.Split(image)
		if !missing && (!refresh || digest != "") {
			continue
		}
		if !mayPull(list, image) {
			if missing {
				return &workload.Refused{What: "the image " + clipText(image, 200) + ", which is not on the server; your provider lets you pull from: " + strings.Join(list, ", ")}
			}
			continue
		}
		var recent int
		if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM audit WHERE tenant_id=$1 AND action='tenancy.image.pull' AND created_at>now()-interval '1 hour'`, int64(t)).Scan(&recent); err != nil {
			return err
		}
		if recent >= pullsAnHour {
			return errPullsMany
		}
		var out tail
		err = m.PullImage(ctx, server, image, &out)
		outcome := "success"
		if err != nil {
			outcome = "failure"
		}
		_ = both(ctx, m.DB, t, platform.AuditEntry{Actor: actor, Action: "tenancy.image.pull", Resource: clipText(image, 200), Outcome: outcome, Category: "change", Details: map[string]any{"server": server}})
		if err != nil {
			return errors.New("The image " + clipText(image, 200) + " could not be pulled: " + err.Error())
		}
	}
	return nil
}

func clipText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// tail keeps the end of a pull's output, which nobody reads unless it
// fails.
type tail struct{ b bytes.Buffer }

func (t *tail) Write(p []byte) (int, error) {
	if t.b.Len() > 64<<10 {
		t.b.Reset()
	}
	return t.b.Write(p)
}

// stackImages are the images a Compose file names.
func stackImages(definition string) []string {
	pins, _, err := imageref.Find("compose.yaml", definition)
	if err != nil {
		return nil
	}
	out := make([]string, len(pins))
	for i, p := range pins {
		out[i] = p.Reference
	}
	return out
}

// StackVersion is what a registry has for one image of a Stack.
type StackVersion struct {
	// Service is the Compose service.
	Service string `json:"service"`
	Image   string `json:"image"`
	// State is current, newer (Target is a later version), moved (the tag
	// now names another image) or unknown, with the reason in Message.
	State   string `json:"state"`
	Target  string `json:"target"`
	Change  string `json:"change"`
	Message string `json:"message"`
}

// StackVersions are a Stack's images and, when some have a later version,
// its Compose file with those in it.
type StackVersions struct {
	Images     []StackVersion `json:"images"`
	Definition string         `json:"definition"`
	Version    int            `json:"version"`
}

// OwnStackVersions looks for later versions of the images of one of the
// tenant's Stacks, in the registries it may pull from.
func (m *Module) OwnStackVersions(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	s, err := m.ownStack(ctx, a.Tenant, r.PathValue("id"))
	if err != nil {
		stackError(w, err)
		return
	}
	list, err := m.pullRegistries(ctx, a.Tenant)
	if err != nil {
		platform.Error(w, 500, "Could not load your registries")
		return
	}
	out := StackVersions{Images: []StackVersion{}, Version: s.Version}
	pins, _, err := imageref.Find("compose.yaml", s.Definition)
	if err != nil {
		platform.Error(w, 409, "The Compose file could not be read")
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var edits []imageref.Edit
	for i, p := range pins {
		v := StackVersion{Service: p.Where, Image: p.Reference, State: "unknown"}
		if i >= 40 {
			v.Message = "Only the first 40 images are looked up"
		} else {
			m.look(ctx, a.Tenant, s.ServerID, list, &v)
		}
		if v.State == "newer" {
			edits = append(edits, imageref.Edit{Where: p.Where, From: p.Reference, To: v.Target})
		}
		out.Images = append(out.Images, v)
	}
	if len(edits) > 0 {
		if out.Definition, err = imageref.Apply("compose.yaml", s.Definition, edits); err != nil {
			out.Definition = ""
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) look(ctx context.Context, t tenant.ID, server string, list []string, v *StackVersion) {
	if m.ImageTags == nil || m.RemoteDigest == nil || m.ImageDigests == nil {
		v.Message = "Registries are not available here"
		return
	}
	if !mayPull(list, v.Image) {
		v.Message = "Not from a registry you may pull from"
		return
	}
	name, tag, digest := imageref.Split(v.Image)
	ctx = tenant.With(ctx, t) // so that no saved credential is used
	if !imageref.Floating(tag) {
		tags, err := m.ImageTags(ctx, server, name)
		if err != nil {
			v.Message = "The registry could not be read"
			return
		}
		tags = slices.DeleteFunc(slices.Clone(tags), func(s string) bool { return !imageref.ValidTag(s) })
		v.State = "current"
		if found := imageref.Newer(tag, tags, "major", 3); len(found) > 0 {
			last := found[len(found)-1]
			to := ""
			if digest != "" {
				if to, err = m.RemoteDigest(ctx, server, imageref.Join(name, last.Tag, "")); err != nil || !imageref.ValidDigest(to) {
					v.State, v.Message = "unknown", "The registry could not be read"
					return
				}
			}
			v.State, v.Target, v.Change = "newer", imageref.Join(name, last.Tag, to), last.Change
		}
		return
	}
	if digest != "" {
		v.State, v.Message = "current", "Pinned to one image"
		return
	}
	now, err := m.RemoteDigest(ctx, server, v.Image)
	if err != nil {
		v.Message = "The registry could not be read"
		return
	}
	have, err := m.ImageDigests(tenant.AsPlatform(ctx), server, v.Image)
	if err != nil {
		v.Message = "The server could not be asked which image it has"
		return
	}
	v.State = "current"
	if !slices.Contains(have, now) {
		v.State = "moved"
	}
}

// PullList is where a tenant may pull images from.
type PullList struct {
	Registries []string `json:"registries"`
}

// OwnRegistries lists where the tenant may pull images from.
func (m *Module) OwnRegistries(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok {
		return
	}
	list, err := m.pullRegistries(r.Context(), a.Tenant)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 500, "Could not load your registries")
		return
	}
	if list == nil {
		list = []string{}
	}
	platform.JSON(w, 200, PullList{list})
}
