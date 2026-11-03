// Package profiles handles continuous profiles on their way to the profile
// store (Grafana Pyroscope, a Core add-on): the push envelope senders use,
// the labels Core stamps on it, the legacy /ingest name, and label
// selectors scoped to what a person may read.
//
// Core reads only the envelope (labels and raw profile bytes), with a small
// protobuf reader of its own: no Pyroscope code is linked into Core, and
// the profiles themselves pass through unread.
package profiles

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"

	"wemanageit/internal/telemetry/model"
)

// Limits on one push.
const (
	MaxSeries     = 1000
	MaxProfile    = 4 << 20
	MaxLabels     = 64
	MaxLabelBytes = 1024
)

// Label is a profile series label.
type Label struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Series is one RawProfileSeries: its labels, and its other fields (the
// samples and annotations) kept as they came, in wire order.
type Series struct {
	Labels []Label
	rest   []field
	json   map[string]json.RawMessage
}

// field is one protobuf field kept verbatim.
type field struct {
	num protowire.Number
	raw []byte // the whole field: tag and value
}

// Push is a push.v1.PushRequest.
type Push struct {
	Series []Series
	json   bool
}

// Field numbers of push.v1 and types.v1.
const (
	pushSeries    = 1 // PushRequest.series
	seriesLabels  = 1 // RawProfileSeries.labels
	seriesSamples = 2 // RawProfileSeries.samples
	sampleRaw     = 1 // RawSample.raw_profile
	labelName     = 1 // LabelPair.name
	labelValue    = 2 // LabelPair.value
)

// IsJSON reports whether a Connect content type is JSON.
func IsJSON(contentType string) bool {
	ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	return ct == "application/json" || ct == "application/connect+json"
}

// DecodePush reads a PushRequest, as protobuf or Connect JSON.
func DecodePush(body []byte, isJSON bool) (Push, error) {
	if isJSON {
		return decodeJSON(body)
	}
	var p Push
	for len(body) > 0 {
		num, typ, n := protowire.ConsumeTag(body)
		if n < 0 {
			return p, errors.New("invalid push request")
		}
		size := protowire.ConsumeFieldValue(num, typ, body[n:])
		if size < 0 {
			return p, errors.New("invalid push request")
		}
		if num == pushSeries && typ == protowire.BytesType {
			v, _ := protowire.ConsumeBytes(body[n:])
			s, err := decodeSeries(v)
			if err != nil {
				return p, err
			}
			p.Series = append(p.Series, s)
			if len(p.Series) > MaxSeries {
				return p, fmt.Errorf("at most %d series per push", MaxSeries)
			}
		}
		body = body[n+size:]
	}
	return p, nil
}

func decodeSeries(b []byte) (Series, error) {
	var s Series
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return s, errors.New("invalid profile series")
		}
		size := protowire.ConsumeFieldValue(num, typ, b[n:])
		if size < 0 {
			return s, errors.New("invalid profile series")
		}
		switch {
		case num == seriesLabels && typ == protowire.BytesType:
			v, _ := protowire.ConsumeBytes(b[n:])
			l, err := decodeLabel(v)
			if err != nil {
				return s, err
			}
			s.Labels = append(s.Labels, l)
		case num == seriesSamples && typ == protowire.BytesType:
			v, _ := protowire.ConsumeBytes(b[n:])
			if err := checkSample(v); err != nil {
				return s, err
			}
			s.rest = append(s.rest, field{num, b[:n+size]})
		default:
			s.rest = append(s.rest, field{num, b[:n+size]})
		}
		b = b[n+size:]
	}
	return s, nil
}

// checkSample refuses a RawSample whose profile is too large.
func checkSample(b []byte) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return errors.New("invalid profile sample")
		}
		size := protowire.ConsumeFieldValue(num, typ, b[n:])
		if size < 0 {
			return errors.New("invalid profile sample")
		}
		if num == sampleRaw && size > MaxProfile+8 {
			return fmt.Errorf("a profile is larger than %d MiB", MaxProfile>>20)
		}
		b = b[n+size:]
	}
	return nil
}

func decodeLabel(b []byte) (Label, error) {
	var l Label
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return l, errors.New("invalid label")
		}
		size := protowire.ConsumeFieldValue(num, typ, b[n:])
		if size < 0 {
			return l, errors.New("invalid label")
		}
		if typ == protowire.BytesType && (num == labelName || num == labelValue) {
			v, _ := protowire.ConsumeBytes(b[n:])
			if num == labelName {
				l.Name = string(v)
			} else {
				l.Value = string(v)
			}
		}
		b = b[n+size:]
	}
	return l, nil
}

// Encode writes the push in the form it was read.
func (p Push) Encode() ([]byte, error) {
	if p.json {
		return p.encodeJSON()
	}
	var out []byte
	for _, s := range p.Series {
		var sb []byte
		for _, l := range s.Labels {
			var lb []byte
			lb = protowire.AppendTag(lb, labelName, protowire.BytesType)
			lb = protowire.AppendString(lb, l.Name)
			lb = protowire.AppendTag(lb, labelValue, protowire.BytesType)
			lb = protowire.AppendString(lb, l.Value)
			sb = protowire.AppendTag(sb, seriesLabels, protowire.BytesType)
			sb = protowire.AppendBytes(sb, lb)
		}
		for _, f := range s.rest {
			sb = append(sb, f.raw...)
		}
		out = protowire.AppendTag(out, pushSeries, protowire.BytesType)
		out = protowire.AppendBytes(out, sb)
	}
	return out, nil
}

// ContentType is the type to forward the encoded push with.
func (p Push) ContentType() string {
	if p.json {
		return "application/json"
	}
	return "application/proto"
}

func decodeJSON(body []byte) (Push, error) {
	var in struct {
		Series []map[string]json.RawMessage `json:"series"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return Push{}, errors.New("invalid push request")
	}
	if len(in.Series) > MaxSeries {
		return Push{}, fmt.Errorf("at most %d series per push", MaxSeries)
	}
	p := Push{json: true}
	for _, raw := range in.Series {
		s := Series{json: raw}
		if l, ok := raw["labels"]; ok {
			if err := json.Unmarshal(l, &s.Labels); err != nil {
				return Push{}, errors.New("invalid labels")
			}
		}
		var samples []struct {
			Raw string `json:"rawProfile"`
		}
		if v, ok := raw["samples"]; ok && json.Unmarshal(v, &samples) == nil {
			for _, sm := range samples {
				if base64.StdEncoding.DecodedLen(len(sm.Raw)) > MaxProfile+8 {
					return Push{}, fmt.Errorf("a profile is larger than %d MiB", MaxProfile>>20)
				}
			}
		}
		p.Series = append(p.Series, s)
	}
	return p, nil
}

func (p Push) encodeJSON() ([]byte, error) {
	series := make([]map[string]json.RawMessage, 0, len(p.Series))
	for _, s := range p.Series {
		out := map[string]json.RawMessage{}
		for k, v := range s.json {
			out[k] = v
		}
		labels := s.Labels
		if labels == nil {
			labels = []Label{}
		}
		b, err := json.Marshal(labels)
		if err != nil {
			return nil, err
		}
		out["labels"] = b
		series = append(series, out)
	}
	return json.Marshal(map[string]any{"series": series})
}

// Stamp is what Core sets on every series from the authenticated sender.
type Stamp struct {
	// Environment and Tenant become wmi_environment and wmi_tenant.
	Environment string
	Tenant      string
	// Fixed are the token's fixed labels.
	Fixed map[string]string
	// Target, when set, resolves a wmi_target label (set by Core's own
	// collectors from the targets Core listed) to that target's Server and
	// service. Unknown targets leave the series without a Server.
	Target func(id string) (environment, service string, ok bool)
}

// TargetLabel names the Profile Target a collector scraped.
const TargetLabel = "wmi_target"

// Apply sets the sender's labels: it drops every wmi_* label a sender set,
// then stamps the token's. It refuses series with too many or too long
// labels, and needs service_name and __name__ on each series.
func (s Stamp) Apply(labels []Label) ([]Label, error) {
	if len(labels) > MaxLabels {
		return nil, fmt.Errorf("at most %d labels per series", MaxLabels)
	}
	env := s.Environment
	out := make([]Label, 0, len(labels)+len(s.Fixed)+2)
	for _, l := range labels {
		if len(l.Name) > MaxLabelBytes || len(l.Value) > MaxLabelBytes {
			return nil, errors.New("a label is too long")
		}
		if l.Name == TargetLabel && s.Target != nil && env == "" {
			if e, service, ok := s.Target(l.Value); ok {
				env = e
				if service != "" {
					out = setLabel(out, "service_name", service)
				}
			}
			continue
		}
		if strings.HasPrefix(l.Name, "wmi_") || model.Reserved(l.Name) {
			continue
		}
		out = setLabel(out, l.Name, l.Value)
	}
	for k, v := range s.Fixed {
		out = setLabel(out, k, v)
	}
	if env != "" {
		out = setLabel(out, model.Environment, env)
	}
	if s.Tenant != "" {
		out = setLabel(out, model.Tenant, s.Tenant)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// setLabel sets name, replacing an earlier value (the last one wins, as
// in Pyroscope).
func setLabel(ls []Label, name, value string) []Label {
	for i := range ls {
		if ls[i].Name == name {
			ls[i].Value = value
			return ls
		}
	}
	return append(ls, Label{name, value})
}

// StampAll applies s to every series of p.
func (p *Push) StampAll(s Stamp) error {
	for i := range p.Series {
		ls, err := s.Apply(p.Series[i].Labels)
		if err != nil {
			return err
		}
		p.Series[i].Labels = ls
	}
	return nil
}
