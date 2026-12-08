package containers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Image is one local image on an engine.
type Image struct {
	ID         string    `json:"id"`
	Tags       []string  `json:"tags"`
	Digests    []string  `json:"digests"`
	Created    time.Time `json:"created"`
	Size       int64     `json:"size"`
	Containers int       `json:"containers"`
	Dangling   bool      `json:"dangling"`
}

// Layer is one entry of an image's build history.
type Layer struct {
	ID        string    `json:"id"`
	Created   time.Time `json:"created"`
	CreatedBy string    `json:"createdBy"`
	Size      int64     `json:"size"`
	Tags      []string  `json:"tags"`
	Comment   string    `json:"comment"`
}

// ImageUpdate compares a local tag with the registry's current digest.
type ImageUpdate struct {
	ImageID string `json:"imageId"`
	Tag     string `json:"tag"`
	// Status is current, available, local (no registry digest) or error.
	Status  string `json:"status"`
	Remote  string `json:"remote,omitempty"`
	Message string `json:"message,omitempty"`
}

var imageID = regexp.MustCompile(`^(sha256:)?[a-f0-9]{12,64}$`)

func validImage(w http.ResponseWriter, r *http.Request) bool {
	if !imageID.MatchString(r.PathValue("image")) {
		platform.Error(w, 400, "Invalid image ID")
		return false
	}
	return true
}

// images reads the engine's images and how many containers use each.
func images(ctx context.Context, e *Engine) ([]Image, error) {
	b, err := e.Call(ctx, "GET", "/images/json", nil)
	if err != nil {
		return nil, err
	}
	c, err := e.Call(ctx, "GET", "/containers/json?all=true", nil)
	if err != nil {
		return nil, err
	}
	return buildImages(b, c)
}

// buildImages joins the engine's images (GET /images/json) with how many
// of its containers (GET /containers/json?all=true) use each.
func buildImages(b, containerList []byte) ([]Image, error) {
	var raw []struct {
		Id          string
		RepoTags    []string
		RepoDigests []string
		Created     int64
		Size        int64
	}
	if json.Unmarshal(b, &raw) != nil {
		return nil, errors.New("Invalid engine response")
	}
	var containers []struct{ ImageID string }
	if json.Unmarshal(containerList, &containers) != nil {
		return nil, errors.New("Invalid engine response")
	}
	used := map[string]int{}
	for _, c := range containers {
		used[c.ImageID]++
	}
	out := make([]Image, 0, len(raw))
	for _, i := range raw {
		img := Image{ID: i.Id, Tags: []string{}, Digests: []string{}, Created: time.Unix(i.Created, 0).UTC(), Size: i.Size, Containers: used[i.Id]}
		for _, t := range i.RepoTags {
			if t != "<none>:<none>" {
				img.Tags = append(img.Tags, t)
			}
		}
		for _, d := range i.RepoDigests {
			if d != "<none>@<none>" {
				img.Digests = append(img.Digests, d)
			}
		}
		img.Dangling = len(img.Tags) == 0
		out = append(out, img)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Created.After(out[b].Created) })
	return out, nil
}

func (m *Module) listImages(w http.ResponseWriter, r *http.Request) {
	res, ok := m.states(w, r, StateImages, StateContainers)
	if !ok {
		return
	}
	list, err := buildImages(res[0].Data, res[1].Data)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, list)
}

// inspectImage returns Docker's raw image inspection. It can include build
// arguments and environment values baked into the image.
func (m *Module) inspectImage(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !validImage(w, r) {
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	b, err := e.Call(r.Context(), "GET", "/images/"+r.PathValue("image")+"/json", nil)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	var data map[string]any
	if json.Unmarshal(b, &data) != nil {
		platform.Error(w, 502, "Invalid engine response")
		return
	}
	platform.JSON(w, 200, data)
}

func (m *Module) imageHistory(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !validImage(w, r) {
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	b, err := e.Call(r.Context(), "GET", "/images/"+r.PathValue("image")+"/history", nil)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	var raw []struct {
		Id        string
		Created   int64
		CreatedBy string
		Size      int64
		Tags      []string
		Comment   string
	}
	if json.Unmarshal(b, &raw) != nil {
		platform.Error(w, 502, "Invalid engine response")
		return
	}
	out := make([]Layer, 0, len(raw))
	for _, l := range raw {
		if l.Tags == nil {
			l.Tags = []string{}
		}
		out = append(out, Layer{ID: l.Id, Created: time.Unix(l.Created, 0).UTC(), CreatedBy: l.CreatedBy, Size: l.Size, Tags: l.Tags, Comment: l.Comment})
	}
	platform.JSON(w, 200, out)
}

var imageTag = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/:@-]{0,511}$`)

// removeImage deletes an image, or untags one reference when tag is given.
// Images used by containers are refused unless force is set, as in Docker.
func (m *Module) removeImage(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !validImage(w, r) {
		return
	}
	var in struct {
		Tag   string `json:"tag"`
		Force bool   `json:"force"`
	}
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	if in.Tag != "" && !imageTag.MatchString(in.Tag) {
		platform.Error(w, 400, "Invalid image tag")
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	target := r.PathValue("image")
	if in.Tag != "" {
		// Only untag references that belong to this image.
		b, err := e.Call(r.Context(), "GET", "/images/"+target+"/json", nil)
		var info struct {
			Id       string
			RepoTags []string
		}
		if err != nil || json.Unmarshal(b, &info) != nil {
			platform.Error(w, 404, "Image not found")
			return
		}
		found := false
		for _, t := range info.RepoTags {
			found = found || t == in.Tag
		}
		if !found {
			platform.Error(w, 400, "That tag does not belong to this image")
			return
		}
		// Tags are limited to URL-safe characters; Docker expects slashes unescaped.
		target = in.Tag
	}
	b, err := e.Call(r.Context(), "DELETE", fmt.Sprintf("/images/%s?force=%t&noprune=false", target, in.Force), nil)
	if err != nil {
		platform.Audit(m.DB, r, "image.remove", r.PathValue("image"), "failure")
		status := 502
		if strings.Contains(err.Error(), "conflict") || strings.Contains(err.Error(), "being used") || strings.Contains(err.Error(), "referenced in multiple") {
			status = 409
		}
		platform.Error(w, status, err.Error())
		return
	}
	var result []map[string]string
	_ = json.Unmarshal(b, &result)
	if result == nil {
		result = []map[string]string{}
	}
	platform.Audit(m.DB, r, "image.remove", r.PathValue("image"), "success")
	platform.JSON(w, 200, result)
}

type pruneExecution struct {
	All         bool
	Environment environments.Environment
	TLS         *environments.TLSCredentials
}

// pruneImages queues removal of dangling images, or of every image no
// container uses when all is set.
func (m *Module) pruneImages(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		All bool `json:"all"`
	}
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	e, c, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return
	}
	label := "Remove dangling images · " + e.Name
	if in.All {
		label = "Remove unused images · " + e.Name
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "image.prune", "images:"+strings.TrimRight(e.Endpoint, "/"), label, pruneExecution{in.All, e, c})
	jobs.Accepted(w, j, err)
}

func (m *Module) executePrune(ctx context.Context, raw json.RawMessage, output io.Writer) error {
	var in pruneExecution
	if err := json.Unmarshal(raw, &in); err != nil {
		return errors.New("Invalid saved prune execution")
	}
	e, err := NewEngine(ctx, in.Environment, in.TLS, m.agentTransport())
	if err != nil {
		return err
	}
	defer e.Close()
	e.HTTP.Timeout = 0
	filter := `{"dangling":["true"]}`
	if in.All {
		filter = `{"dangling":["false"]}`
		fmt.Fprintf(output, "Removing images that no container uses on %s.\n", in.Environment.Name)
	} else {
		fmt.Fprintf(output, "Removing dangling (untagged) images on %s.\n", in.Environment.Name)
	}
	b, err := e.Call(ctx, "POST", "/images/prune?filters="+url.QueryEscape(filter), nil)
	if err != nil {
		return err
	}
	var result struct {
		ImagesDeleted []struct {
			Untagged string
			Deleted  string
		}
		SpaceReclaimed int64
	}
	if json.Unmarshal(b, &result) != nil {
		return errors.New("Invalid prune response; inspect the engine before retrying")
	}
	for _, d := range result.ImagesDeleted {
		if d.Untagged != "" {
			fmt.Fprintf(output, "Untagged %s\n", d.Untagged)
		}
		if d.Deleted != "" {
			fmt.Fprintf(output, "Deleted %s\n", d.Deleted)
		}
	}
	fmt.Fprintf(output, "Reclaimed %s.\n", humanBytes(result.SpaceReclaimed))
	return nil
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

const maxUpdateChecks = 100

// checkUpdates compares each tagged image's pulled digest with the digest
// its registry currently serves for that tag. Nothing is pulled.
func (m *Module) checkUpdates(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator") {
		return
	}
	if m.RemoteDigest == nil {
		platform.Error(w, 503, "Registry lookups are unavailable")
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	list, err := images(r.Context(), e)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	var checks []ImageUpdate
	digests := map[string][]string{}
	for _, img := range list {
		digests[img.ID] = img.Digests
		for _, tag := range img.Tags {
			checks = append(checks, ImageUpdate{ImageID: img.ID, Tag: tag})
		}
	}
	if len(checks) > maxUpdateChecks {
		checks = checks[:maxUpdateChecks]
	}
	envID := r.PathValue("id")
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i := range checks {
		c := &checks[i]
		if len(digests[c.ImageID]) == 0 {
			c.Status, c.Message = "local", "Built or loaded on this engine; there is no registry digest to compare"
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
			defer cancel()
			remote, err := m.RemoteDigest(ctx, envID, c.Tag)
			if err != nil {
				c.Status, c.Message = "error", err.Error()
				return
			}
			c.Remote, c.Status = remote, "available"
			for _, d := range digests[c.ImageID] {
				if strings.HasSuffix(d, "@"+remote) {
					c.Status = "current"
				}
			}
		}()
	}
	wg.Wait()
	if checks == nil {
		checks = []ImageUpdate{}
	}
	platform.JSON(w, 200, checks)
}
