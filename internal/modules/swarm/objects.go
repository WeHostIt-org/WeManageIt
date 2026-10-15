package swarm

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"wemanageit/internal/platform"
)

// Configs and secrets are immutable in Swarm: only their labels change.
// New content is a new object, which rotation creates and moves the
// services that use the old one onto.

func (m *Module) registerObjects(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/swarms/{id}/configs", m.kind("configs", m.listObjects))
	mux.HandleFunc("POST /api/swarms/{id}/configs", m.kind("configs", m.createObject))
	mux.HandleFunc("GET /api/swarms/{id}/configs/{object}", m.kind("configs", m.readObject))
	mux.HandleFunc("PUT /api/swarms/{id}/configs/{object}", m.kind("configs", m.labelObject))
	mux.HandleFunc("DELETE /api/swarms/{id}/configs/{object}", m.kind("configs", m.removeObject))
	mux.HandleFunc("POST /api/swarms/{id}/configs/{object}/rotate", m.kind("configs", m.rotateObject))
	mux.HandleFunc("GET /api/swarms/{id}/secrets", m.kind("secrets", m.listObjects))
	mux.HandleFunc("POST /api/swarms/{id}/secrets", m.kind("secrets", m.createObject))
	mux.HandleFunc("GET /api/swarms/{id}/secrets/{object}", m.kind("secrets", m.readObject))
	mux.HandleFunc("PUT /api/swarms/{id}/secrets/{object}", m.kind("secrets", m.labelObject))
	mux.HandleFunc("DELETE /api/swarms/{id}/secrets/{object}", m.kind("secrets", m.removeObject))
	mux.HandleFunc("POST /api/swarms/{id}/secrets/{object}/rotate", m.kind("secrets", m.rotateObject))
}

// kind binds a handler to configs or secrets.
func (m *Module) kind(kind string, h func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { h(w, r, kind) }
}

// RotationLabel names the config or secret a rotated object replaces, so
// its versions can be found.
const RotationLabel = "io.wemanageit.rotation.base"

// Object is a config or secret. Data is a config's content; secret data is
// never returned.
type Object struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels"`
	// Templating is the template driver, such as golang.
	Templating string `json:"templating,omitempty"`
	// Driver is a secret's external driver.
	Driver    string   `json:"driver,omitempty"`
	Stack     string   `json:"stack,omitempty"`
	Base      string   `json:"base"`
	UsedBy    []string `json:"usedBy"`
	Data      *string  `json:"data,omitempty"`
	Binary    bool     `json:"binary,omitempty"`
	Version   int      `json:"version"`
	CreatedAt string   `json:"createdAt"`
	UpdatedAt string   `json:"updatedAt"`
}

// ObjectInput creates a config or secret.
type ObjectInput struct {
	Name   string            `json:"name"`
	Data   string            `json:"data"`
	Labels map[string]string `json:"labels"`
	// Templating is a template driver: golang, or a plugin's name.
	Templating string `json:"templating"`
	// Driver and DriverOptions select an external secret store plugin
	// (secrets only); data is then left to the driver.
	Driver        string            `json:"driver"`
	DriverOptions map[string]string `json:"driverOptions"`
}

// RotateInput replaces a config or secret's content.
type RotateInput struct {
	Data string `json:"data"`
	// Labels for the new version; empty keeps the old ones.
	Labels map[string]string `json:"labels"`
	// RemoveOld removes the old version once no service uses it.
	RemoveOld bool `json:"removeOld"`
}

// Rotation is what a rotation did.
type Rotation struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Updated  []string          `json:"updated"`
	Failed   map[string]string `json:"failed"`
	Removed  bool              `json:"removed"`
	Retained string            `json:"retained,omitempty"`
}

var (
	driverName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.:/-]{0,127}$`)
	versioned  = regexp.MustCompile(`^(.+)\.v([0-9]{1,6})$`)
)

func singular(kind string) string { return strings.TrimSuffix(kind, "s") }

func (o rawObject) object(kind string, users map[string][]string) Object {
	out := Object{ID: o.ID, Name: o.Spec.Name, Labels: o.Spec.Labels, Version: o.Version.Index, CreatedAt: o.CreatedAt, UpdatedAt: o.UpdatedAt, UsedBy: users[o.ID]}
	if out.Labels == nil {
		out.Labels = map[string]string{}
	}
	if out.UsedBy == nil {
		out.UsedBy = []string{}
	}
	if o.Spec.Templating != nil {
		out.Templating = o.Spec.Templating.Name
	}
	if o.Spec.Driver != nil {
		out.Driver = o.Spec.Driver.Name
	}
	out.Stack = out.Labels[StackLabel]
	out.Base = baseName(out.Name, out.Labels)
	return out
}

// baseName is the name a config or secret's versions share.
func baseName(name string, labels map[string]string) string {
	if b := labels[RotationLabel]; b != "" {
		return b
	}
	if m := versioned.FindStringSubmatch(name); m != nil {
		return m[1]
	}
	return name
}

// users maps config or secret IDs to the services that use them.
func users(services []rawService, kind string) map[string][]string {
	out := map[string][]string{}
	key, idKey := "Configs", "ConfigID"
	if kind == "secrets" {
		key, idKey = "Secrets", "SecretID"
	}
	for _, s := range services {
		tt, _ := s.Spec["TaskTemplate"].(map[string]any)
		cs, _ := tt["ContainerSpec"].(map[string]any)
		for _, ref := range anyList(cs[key]) {
			id := str(ref[idKey])
			out[id] = append(out[id], str(s.Spec["Name"]))
		}
	}
	return out
}

func objectPath(w http.ResponseWriter, r *http.Request, kind string) (string, bool) {
	ref := r.PathValue("object")
	if !objectRef.MatchString(ref) {
		platform.Error(w, 400, "Invalid "+singular(kind))
		return "", false
	}
	return "/" + kind + "/" + url.PathEscape(ref), true
}

func (m *Module) listObjects(w http.ResponseWriter, r *http.Request, kind string) {
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	var list []rawObject
	if err := call(r.Context(), c.Engine, "GET", "/"+kind, nil, &list); err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	services, err := m.services(r.Context(), c)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	used := users(services, kind)
	out := []Object{}
	for _, o := range list {
		out = append(out, o.object(kind, used))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Base != out[j].Base {
			return out[i].Base < out[j].Base
		}
		return out[i].CreatedAt > out[j].CreatedAt
	})
	platform.JSON(w, 200, out)
}

func (m *Module) readObject(w http.ResponseWriter, r *http.Request, kind string) {
	p, ok := objectPath(w, r, kind)
	if !ok {
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	var o rawObject
	if err := call(r.Context(), c.Engine, "GET", p, nil, &o); err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	services, err := m.services(r.Context(), c)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	out := o.object(kind, users(services, kind))
	if kind == "configs" {
		if b, err := base64.StdEncoding.DecodeString(o.Spec.Data); err == nil {
			if utf8.Valid(b) {
				text := string(b)
				out.Data = &text
			} else {
				out.Binary = true
			}
		}
	}
	platform.JSON(w, 200, out)
}

func (in *ObjectInput) validate(kind string) error {
	in.Name = strings.TrimSpace(in.Name)
	if !objectRef.MatchString(in.Name) || len(in.Name) > 64 {
		return fmt.Errorf("Use a %s name of letters, digits, ., _ and - (up to 64)", singular(kind))
	}
	if err := validLabels(in.Labels); err != nil {
		return err
	}
	if in.Templating != "" && !driverName.MatchString(in.Templating) {
		return errors.New("Enter a template driver such as golang")
	}
	if in.Driver != "" {
		if kind != "secrets" {
			return errors.New("Only secrets have external drivers")
		}
		if !driverName.MatchString(in.Driver) || len(in.DriverOptions) > 32 {
			return errors.New("Enter the secret driver plugin's name (and at most 32 options)")
		}
		if err := validLabels(in.DriverOptions); err != nil {
			return errors.New("Driver options are not valid")
		}
		return nil
	}
	if in.Data == "" {
		return fmt.Errorf("Enter the %s's content", singular(kind))
	}
	if len(in.Data) > 500<<10 {
		return fmt.Errorf("A %s holds at most 500 KiB", singular(kind))
	}
	return nil
}

func spec(in ObjectInput) map[string]any {
	s := map[string]any{"Name": in.Name, "Labels": in.Labels}
	if in.Labels == nil {
		s["Labels"] = map[string]string{}
	}
	if in.Driver != "" {
		s["Driver"] = map[string]any{"Name": in.Driver, "Options": in.DriverOptions}
	} else {
		s["Data"] = base64.StdEncoding.EncodeToString([]byte(in.Data))
	}
	if in.Templating != "" {
		s["Templating"] = map[string]any{"Name": in.Templating}
	}
	return s
}

func (m *Module) createObject(w http.ResponseWriter, r *http.Request, kind string) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ObjectInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(kind); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	var out struct{ ID string }
	resource := c.Swarm.ID + "/" + singular(kind) + "/" + in.Name
	if err := call(r.Context(), c.Engine, "POST", "/"+kind+"/create", spec(in), &out); err != nil {
		platform.Audit(m.DB, r, "swarm."+singular(kind)+".create", resource, "failure")
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	platform.Audit(m.DB, r, "swarm."+singular(kind)+".create", resource, "success")
	platform.JSON(w, 201, map[string]string{"id": out.ID})
}

// LabelInput replaces a config or secret's labels, the only thing Swarm
// lets change.
type LabelInput struct {
	Labels  map[string]string `json:"labels"`
	Version int               `json:"version"`
}

func (m *Module) labelObject(w http.ResponseWriter, r *http.Request, kind string) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, ok := objectPath(w, r, kind)
	if !ok {
		return
	}
	var in LabelInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := validLabels(in.Labels); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	var o rawObject
	if err := call(r.Context(), c.Engine, "GET", p, nil, &o); err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	if in.Version != 0 && in.Version != o.Version.Index {
		platform.Error(w, 409, "This "+singular(kind)+" changed since it was read; reload it and try again")
		return
	}
	labels := in.Labels
	if labels == nil {
		labels = map[string]string{}
	}
	// Labels that tie it to its stack and versions stay.
	for _, keep := range []string{StackLabel, RotationLabel} {
		if v, ok := o.Spec.Labels[keep]; ok {
			labels[keep] = v
		}
	}
	// Docker takes the whole spec back; data and driver cannot change.
	body := map[string]any{"Name": o.Spec.Name, "Labels": labels}
	if o.Spec.Data != "" && kind == "configs" {
		body["Data"] = o.Spec.Data
	}
	if o.Spec.Templating != nil {
		body["Templating"] = map[string]any{"Name": o.Spec.Templating.Name}
	}
	if o.Spec.Driver != nil {
		body["Driver"] = map[string]any{"Name": o.Spec.Driver.Name}
	}
	resource := c.Swarm.ID + "/" + singular(kind) + "/" + o.Spec.Name
	if err := call(r.Context(), c.Engine, "POST", "/"+kind+"/"+url.PathEscape(o.ID)+"/update?version="+strconv.Itoa(o.Version.Index), body, nil); err != nil {
		platform.Audit(m.DB, r, "swarm."+singular(kind)+".label", resource, "failure")
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	platform.Audit(m.DB, r, "swarm."+singular(kind)+".label", resource, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) removeObject(w http.ResponseWriter, r *http.Request, kind string) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, ok := objectPath(w, r, kind)
	if !ok {
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	resource := c.Swarm.ID + "/" + singular(kind) + "/" + r.PathValue("object")
	if err := call(r.Context(), c.Engine, "DELETE", p, nil, nil); err != nil {
		platform.Audit(m.DB, r, "swarm."+singular(kind)+".remove", resource, "failure")
		status, message := engineStatus(err), err.Error()
		if strings.Contains(message, "in use") {
			status = 409
		}
		platform.Error(w, status, message)
		return
	}
	platform.Audit(m.DB, r, "swarm."+singular(kind)+".remove", resource, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// rotateObject creates the next version of a config or secret with new
// content, moves every service that uses the old version onto it (each
// rolling out with its update policy), and can then remove the old one.
func (m *Module) rotateObject(w http.ResponseWriter, r *http.Request, kind string) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, ok := objectPath(w, r, kind)
	if !ok {
		return
	}
	var in RotateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	ctx := r.Context()
	var old rawObject
	if err := call(ctx, c.Engine, "GET", p, nil, &old); err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	if old.Spec.Driver != nil {
		platform.Error(w, 409, "This secret's content comes from the "+old.Spec.Driver.Name+" driver; rotate it there")
		return
	}
	labels := in.Labels
	if len(labels) == 0 {
		labels = map[string]string{}
		for k, v := range old.Spec.Labels {
			labels[k] = v
		}
	}
	base := baseName(old.Spec.Name, old.Spec.Labels)
	labels[RotationLabel] = base
	if v, ok := old.Spec.Labels[StackLabel]; ok {
		labels[StackLabel] = v
	}
	next, err := m.nextName(ctx, c, kind, base)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	input := ObjectInput{Name: next, Data: in.Data, Labels: labels}
	if old.Spec.Templating != nil {
		input.Templating = old.Spec.Templating.Name
	}
	if err = input.validate(kind); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	resource := c.Swarm.ID + "/" + singular(kind) + "/" + base
	var created struct{ ID string }
	if err = call(ctx, c.Engine, "POST", "/"+kind+"/create", spec(input), &created); err != nil {
		platform.Audit(m.DB, r, "swarm."+singular(kind)+".rotate", resource, "failure")
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	out := Rotation{ID: created.ID, Name: next, Updated: []string{}, Failed: map[string]string{}}
	services, err := m.services(ctx, c)
	if err != nil {
		out.Failed["services"] = err.Error()
	}
	key, idKey, nameKey := "Configs", "ConfigID", "ConfigName"
	if kind == "secrets" {
		key, idKey, nameKey = "Secrets", "SecretID", "SecretName"
	}
	for _, s := range services {
		tt, _ := s.Spec["TaskTemplate"].(map[string]any)
		cs, _ := tt["ContainerSpec"].(map[string]any)
		refs, _ := cs[key].([]any)
		changed := false
		for _, ref := range refs {
			rm, _ := ref.(map[string]any)
			if str(rm[idKey]) == old.ID {
				rm[idKey], rm[nameKey] = created.ID, next
				changed = true
			}
		}
		if !changed {
			continue
		}
		name := str(s.Spec["Name"])
		if _, err := m.update(ctx, c, s, s.Spec, ""); err != nil {
			out.Failed[name] = err.Error()
			continue
		}
		out.Updated = append(out.Updated, name)
	}
	switch {
	case !in.RemoveOld:
		out.Retained = "Kept " + old.Spec.Name + "; remove it once you no longer need to roll back"
	case len(out.Failed) > 0:
		out.Retained = "Kept " + old.Spec.Name + " because not every service moved to the new version"
	default:
		if err := call(ctx, c.Engine, "DELETE", "/"+kind+"/"+url.PathEscape(old.ID), nil, nil); err != nil {
			out.Retained = "Kept " + old.Spec.Name + ": " + err.Error()
		} else {
			out.Removed = true
		}
	}
	outcome := "success"
	if len(out.Failed) > 0 {
		outcome = "failure"
	}
	platform.Audit(m.DB, r, "swarm."+singular(kind)+".rotate", resource, outcome)
	platform.JSON(w, 200, out)
}

// nextName is the name of a config or secret's next version: base.vN.
func (m *Module) nextName(ctx context.Context, c *Conn, kind, base string) (string, error) {
	var list []rawObject
	if err := call(ctx, c.Engine, "GET", "/"+kind, nil, &list); err != nil {
		return "", err
	}
	n := 1
	for _, o := range list {
		if baseName(o.Spec.Name, o.Spec.Labels) != base {
			continue
		}
		if mm := versioned.FindStringSubmatch(o.Spec.Name); mm != nil && mm[1] == base {
			if v, _ := strconv.Atoi(mm[2]); v > n {
				n = v
			}
		}
	}
	return fmt.Sprintf("%s.v%d", base, n+1), nil
}
