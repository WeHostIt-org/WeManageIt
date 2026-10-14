package kubernetes

import (
	buf "bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// Helm releases, read from the Secrets Helm keeps them in
// (sh.helm.release.v1.<name>.v<revision>, type helm.sh/release.v1): one
// per revision, holding the chart, the values and the rendered manifest.

// HelmRelease is a release's latest revision.
type HelmRelease struct {
	Name         string    `json:"name"`
	Namespace    string    `json:"namespace"`
	Revision     int       `json:"revision"`
	Status       string    `json:"status"`
	Chart        string    `json:"chart"`
	ChartVersion string    `json:"chartVersion"`
	AppVersion   string    `json:"appVersion"`
	Updated      time.Time `json:"updated"`
	Description  string    `json:"description,omitempty"`
}

// HelmRevision is one revision in a release's history.
type HelmRevision struct {
	Revision     int       `json:"revision"`
	Status       string    `json:"status"`
	ChartVersion string    `json:"chartVersion"`
	AppVersion   string    `json:"appVersion"`
	Updated      time.Time `json:"updated"`
	Description  string    `json:"description"`
}

// HelmDetail is one release in detail.
type HelmDetail struct {
	HelmRelease
	History []HelmRevision `json:"history"`
	Notes   string         `json:"notes"`
	// Values are the values the release was installed or upgraded with,
	// as YAML; hidden unless the person may read Secret values, since
	// values often hold passwords.
	Values       string      `json:"values"`
	ValuesHidden bool        `json:"valuesHidden"`
	Manifest     string      `json:"manifest"`
	Objects      []AppObject `json:"objects"`
	Source       *HelmSource `json:"source"`
}

// helmRecord is the release as Helm stores it.
type helmRecord struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	Version   int    `json:"version"`
	Info      struct {
		Status        string    `json:"status"`
		LastDeployed  time.Time `json:"last_deployed"`
		FirstDeployed time.Time `json:"first_deployed"`
		Description   string    `json:"description"`
		Notes         string    `json:"notes"`
	} `json:"info"`
	Chart struct {
		Metadata struct {
			Name       string `json:"name"`
			Version    string `json:"version"`
			AppVersion string `json:"appVersion"`
		} `json:"metadata"`
	} `json:"chart"`
	Config   map[string]any `json:"config"`
	Manifest string         `json:"manifest"`
}

// decodeRelease unpacks a release Secret's data: base64 (from the API),
// then base64 and gzip (Helm's own encoding).
func decodeRelease(data string) (helmRecord, error) {
	var rec helmRecord
	outer, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return rec, err
	}
	inner, err := base64.StdEncoding.DecodeString(string(outer))
	if err != nil {
		return rec, err
	}
	raw := inner
	if len(inner) > 2 && inner[0] == 0x1f && inner[1] == 0x8b {
		zr, err := gzip.NewReader(buf.NewReader(inner))
		if err != nil {
			return rec, err
		}
		if raw, err = io.ReadAll(io.LimitReader(zr, 64<<20)); err != nil {
			return rec, err
		}
	}
	err = json.Unmarshal(raw, &rec)
	return rec, err
}

func (m *Module) helmRecords(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, ns, name string) ([]helmRecord, error) {
	sel := "owner=helm"
	if name != "" {
		sel += ",name=" + name
	}
	var list struct {
		Items []struct {
			Type string            `json:"type"`
			Data map[string]string `json:"data"`
		} `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/api/v1"+scope(ns)+"/secrets?labelSelector="+url.QueryEscape(sel), &list); err != nil {
		return nil, err
	}
	out := []helmRecord{}
	for _, s := range list.Items {
		if s.Type != "helm.sh/release.v1" {
			continue
		}
		if rec, err := decodeRelease(s.Data["release"]); err == nil {
			out = append(out, rec)
		}
	}
	return out, nil
}

func toRelease(r helmRecord) HelmRelease {
	return HelmRelease{Name: r.Name, Namespace: r.Namespace, Revision: r.Version, Status: r.Info.Status, Chart: r.Chart.Metadata.Name,
		ChartVersion: r.Chart.Metadata.Version, AppVersion: r.Chart.Metadata.AppVersion, Updated: r.Info.LastDeployed, Description: r.Info.Description}
}

// ReadReleases lists each release's latest revision.
func (m *Module) ReadReleases(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, ns string) ([]HelmRelease, error) {
	records, err := m.helmRecords(ctx, e, c, ns, "")
	if err != nil {
		return nil, err
	}
	latest := map[string]helmRecord{}
	for _, r := range records {
		key := r.Namespace + "/" + r.Name
		if cur, ok := latest[key]; !ok || r.Version > cur.Version {
			latest[key] = r
		}
	}
	out := []HelmRelease{}
	for _, r := range latest {
		out = append(out, toRelease(r))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Namespace+"/"+out[i].Name < out[j].Namespace+"/"+out[j].Name })
	return out, nil
}

func (m *Module) listReleases(w http.ResponseWriter, r *http.Request) {
	e, c, ns, a, ok := m.dashboard(w, r)
	if !ok {
		return
	}
	out, err := m.ReadReleases(r.Context(), e, c, ns)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, keep(a, out, func(x HelmRelease) string { return x.Namespace }))
}

// maskManifest hides Secret values in a rendered manifest.
func maskManifest(manifest string) string {
	dec := yaml.NewDecoder(buf.NewReader([]byte(manifest)))
	var out buf.Buffer
	for {
		var doc map[string]any
		if err := dec.Decode(&doc); err != nil {
			break
		}
		if doc == nil {
			continue
		}
		doc = normalize(doc).(map[string]any)
		out.WriteString("---\n")
		out.WriteString(toYAML(maskSecret(doc)))
	}
	return out.String()
}

func manifestObjects(manifest string) []AppObject {
	out := []AppObject{}
	dec := yaml.NewDecoder(buf.NewReader([]byte(manifest)))
	for {
		var doc map[string]any
		if err := dec.Decode(&doc); err != nil {
			break
		}
		if doc == nil {
			continue
		}
		doc = normalize(doc).(map[string]any)
		_, kind, _, name := identity(doc)
		if kind != "" {
			out = append(out, AppObject{Kind: kind, Name: name})
		}
	}
	return out
}

func (m *Module) releaseDetail(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, a Access, ns, name string) (HelmDetail, error) {
	records, err := m.helmRecords(ctx, e, c, ns, name)
	if err != nil {
		return HelmDetail{}, err
	}
	if len(records) == 0 {
		return HelmDetail{}, errors.New("Release not found")
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Version > records[j].Version })
	cur := records[0]
	out := HelmDetail{HelmRelease: toRelease(cur), History: []HelmRevision{}, Notes: cur.Info.Notes, Objects: manifestObjects(cur.Manifest)}
	for _, r := range records {
		out.History = append(out.History, HelmRevision{Revision: r.Version, Status: r.Info.Status, ChartVersion: r.Chart.Metadata.Version,
			AppVersion: r.Chart.Metadata.AppVersion, Updated: r.Info.LastDeployed, Description: r.Info.Description})
	}
	if a.Can(VerbSecrets, ns) {
		if len(cur.Config) > 0 {
			out.Values = toYAML(cur.Config)
		}
		out.Manifest = cur.Manifest
	} else {
		out.ValuesHidden = len(cur.Config) > 0
		out.Manifest = maskManifest(cur.Manifest)
	}
	return out, nil
}

func (m *Module) release(w http.ResponseWriter, r *http.Request) {
	e, c, ns, name, a, ok := m.objectRef(w, r)
	if !ok {
		return
	}
	out, err := m.releaseDetail(r.Context(), e, c, a, ns, name)
	if err != nil {
		if err.Error() == "Release not found" {
			platform.Error(w, 404, err.Error())
			return
		}
		platform.Error(w, 502, err.Error())
		return
	}
	out.Source = m.helmSource(r.Context(), e.ID, ns, name)
	if !out.ValuesHidden && out.Values != "" {
		m.auditDetails(r, "kubernetes.helm.values.read", e.ID, map[string]string{"namespace": ns, "release": name, "revision": strconv.Itoa(out.Revision)})
	}
	platform.JSON(w, 200, out)
}
