package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// firewallTag is the tag a DigitalOcean firewall covers.
func firewallTag(id string) string { return doTag("wmi-firewall", id) }

// coverTag makes a firewall cover its tag. Both calls may be repeated.
func (d *digitalocean) coverTag(ctx context.Context, firewall string) error {
	if !doIDPattern(firewall) {
		return &ProviderError{Status: 400, Message: "Not a DigitalOcean firewall ID", Definite: true}
	}
	if _, err := d.do(ctx, "POST", "/tags", map[string]string{"name": firewallTag(firewall)}, nil); err != nil {
		return err
	}
	_, err := d.do(ctx, "POST", "/firewalls/"+firewall+"/tags", map[string]any{"tags": []string{firewallTag(firewall)}}, nil)
	return err
}

// doIDPattern is an ID that is safe in a path: letters, digits, dashes,
// and the dots and colons of an address.
func doIDPattern(id string) bool {
	return id != "" && len(id) <= 100 && !strings.Contains(id, "..") && strings.Trim(strings.ToLower(id), "0123456789abcdefghijklmnopqrstuvwxyz-.:") == ""
}

// Act: DigitalOcean has no rescue system in its API, and a rebuild takes
// no new user data.
func (d *digitalocean) Act(ctx context.Context, id, action string, in ActInput) error {
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return &ProviderError{Status: 400, Message: "Not a Droplet ID", Definite: true}
	}
	var body map[string]any
	switch action {
	case "reboot":
		body = map[string]any{"type": "reboot"}
	case "rebuild":
		body = map[string]any{"type": "rebuild", "image": imageRef(in.Image)}
	case "snapshot":
		// A Droplet's snapshot takes no tags: its name carries the
		// operation (snapshotName).
		body = map[string]any{"type": "snapshot", "name": in.Name}
	default:
		return unknownAction("DigitalOcean")
	}
	_, err := d.do(ctx, "POST", "/droplets/"+id+"/actions", body, nil)
	return err
}

func doTags(list []string) map[string]string {
	tags := map[string]string{}
	for _, t := range list {
		k, v, _ := strings.Cut(t, ":")
		tags[k] = v
	}
	return cleanTags(tags)
}

func doTime(s string) *time.Time {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return &t
	}
	return nil
}

func (d *digitalocean) each(ctx context.Context, path string, page func(raw json.RawMessage) (doLinks, error)) error {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	for n := 1; ; n++ {
		if n > maxPages {
			return errors.New("DigitalOcean lists more than 50 pages")
		}
		var raw json.RawMessage
		if _, err := d.do(ctx, "GET", path+sep+url.Values{"page": {strconv.Itoa(n)}, "per_page": {"100"}}.Encode(), nil, &raw); err != nil {
			return err
		}
		l, err := page(raw)
		if err != nil {
			return errors.New("The provider's answer is not what WeManageIt expects")
		}
		if l.Links.Pages.Next == "" {
			return nil
		}
	}
}

type doVolume struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Size       float64  `json:"size_gigabytes"`
	CreatedAt  string   `json:"created_at"`
	DropletIDs []int64  `json:"droplet_ids"`
	Tags       []string `json:"tags"`
	Region     struct {
		Slug string `json:"slug"`
	} `json:"region"`
}

func (v doVolume) resource() Resource {
	r := Resource{Kind: "volume", ID: clip(v.ID, 100), Name: clip(v.Name, maxNameText), Location: clip(v.Region.Slug, 64), SizeGB: v.Size,
		Tags: doTags(v.Tags), Created: doTime(v.CreatedAt)}
	if len(v.DropletIDs) > 0 {
		r.Attached, r.InUse = strconv.FormatInt(v.DropletIDs[0], 10), true
	}
	return r
}

type doFirewall struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Status     string  `json:"status"`
	CreatedAt  string  `json:"created_at"`
	Inbound    []any   `json:"inbound_rules"`
	DropletIDs []int64 `json:"droplet_ids"`
}

func (f doFirewall) resource() Resource {
	return Resource{Kind: "firewall", ID: clip(f.ID, 100), Name: clip(f.Name, maxNameText), Status: clip(f.Status, 32),
		Detail: count(len(f.Inbound), "rule"), InUse: len(f.DropletIDs) > 0, Created: doTime(f.CreatedAt), Tags: map[string]string{}}
}

type doVPC struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Region    string `json:"region"`
	Range     string `json:"ip_range"`
	Default   bool   `json:"default"`
	CreatedAt string `json:"created_at"`
}

func (v doVPC) resource() Resource {
	// DigitalOcean never deletes a region's default network, and does not
	// say in the list whether others have members.
	return Resource{Kind: "network", ID: clip(v.ID, 100), Name: clip(v.Name, maxNameText), Location: clip(v.Region, 64), Detail: cleanAddress(v.Range),
		InUse: v.Default, Protected: v.Default, Created: doTime(v.CreatedAt), Tags: map[string]string{}}
}

type doKey struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
}

func (k doKey) resource() Resource {
	return Resource{Kind: "ssh-key", ID: strconv.FormatInt(k.ID, 10), Name: clip(k.Name, maxNameText), Detail: clip(k.Fingerprint, 100), Tags: map[string]string{}}
}

func (d *digitalocean) Resources(ctx context.Context) ([]Resource, error) {
	out := []Resource{}
	for _, path := range []string{"/snapshots", "/volumes", "/reserved_ips", "/firewalls", "/vpcs", "/account/keys"} {
		if err := d.each(ctx, path, func(raw json.RawMessage) (doLinks, error) {
			var res struct {
				doLinks
				Snapshots []struct {
					ID           string   `json:"id"`
					Name         string   `json:"name"`
					ResourceID   string   `json:"resource_id"`
					ResourceType string   `json:"resource_type"`
					Regions      []string `json:"regions"`
					Size         float64  `json:"size_gigabytes"`
					CreatedAt    string   `json:"created_at"`
					Tags         []string `json:"tags"`
				} `json:"snapshots"`
				Volumes     []doVolume `json:"volumes"`
				ReservedIPs []struct {
					IP     string `json:"ip"`
					Region struct {
						Slug string `json:"slug"`
					} `json:"region"`
					Droplet *struct {
						ID int64 `json:"id"`
					} `json:"droplet"`
				} `json:"reserved_ips"`
				Firewalls []doFirewall `json:"firewalls"`
				VPCs      []doVPC      `json:"vpcs"`
				Keys      []doKey      `json:"ssh_keys"`
			}
			if err := json.Unmarshal(raw, &res); err != nil {
				return res.doLinks, err
			}
			for _, s := range res.Snapshots {
				r := Resource{Kind: "snapshot", ID: clip(s.ID, 100), Name: clip(s.Name, maxNameText), SizeGB: s.Size, Status: "available", Tags: doTags(s.Tags), Created: doTime(s.CreatedAt)}
				if op := opOfName(s.Name); op != "" {
					r.Tags[tagOp] = op
				}
				if s.ResourceType == "droplet" {
					r.Attached = clip(s.ResourceID, 100)
				} else {
					r.Detail = "Volume snapshot"
				}
				if len(s.Regions) > 0 {
					r.Location = clip(s.Regions[0], 64)
				}
				out = append(out, r)
			}
			for _, v := range res.Volumes {
				out = append(out, v.resource())
			}
			for _, a := range res.ReservedIPs {
				r := Resource{Kind: "ip", ID: cleanAddress(a.IP), Name: cleanAddress(a.IP), Detail: cleanAddress(a.IP), Location: clip(a.Region.Slug, 64), Tags: map[string]string{}}
				if a.Droplet != nil && a.Droplet.ID != 0 {
					r.Attached, r.InUse = strconv.FormatInt(a.Droplet.ID, 10), true
				}
				out = append(out, r)
			}
			for _, f := range res.Firewalls {
				out = append(out, f.resource())
			}
			for _, v := range res.VPCs {
				out = append(out, v.resource())
			}
			for _, k := range res.Keys {
				out = append(out, k.resource())
			}
			return res.doLinks, nil
		}); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (d *digitalocean) CreateResource(ctx context.Context, in ResourceRequest) (Resource, error) {
	tags := []string{}
	for k, v := range in.Tags {
		tags = append(tags, doTag(k, v))
	}
	var path string
	body := map[string]any{"name": in.Name}
	switch in.Kind {
	case "ssh-key":
		path, body["public_key"] = "/account/keys", in.PublicKey
	case "network":
		path, body["region"], body["ip_range"] = "/vpcs", in.Location, in.Range
	case "volume":
		path, body["region"], body["size_gigabytes"], body["filesystem_type"], body["tags"] = "/volumes", in.Location, in.SizeGB, "ext4", tags
	case "firewall":
		inbound := []map[string]any{}
		for _, r := range in.Rules {
			x := map[string]any{"protocol": r.Protocol, "sources": map[string]any{"addresses": r.from()}}
			if r.Protocol != "icmp" {
				x["ports"] = firstNonEmpty(r.Ports, "all")
			}
			inbound = append(inbound, x)
		}
		// Without outbound rules DigitalOcean lets nothing out.
		outbound := []map[string]any{}
		for _, p := range []string{"tcp", "udp", "icmp"} {
			x := map[string]any{"protocol": p, "destinations": map[string]any{"addresses": everywhere}}
			if p != "icmp" {
				x["ports"] = "all"
			}
			outbound = append(outbound, x)
		}
		path, body["inbound_rules"], body["outbound_rules"] = "/firewalls", inbound, outbound
	default:
		return Resource{}, unknownAction("DigitalOcean")
	}
	var res struct {
		Key      doKey      `json:"ssh_key"`
		VPC      doVPC      `json:"vpc"`
		Volume   doVolume   `json:"volume"`
		Firewall doFirewall `json:"firewall"`
	}
	if _, err := d.do(ctx, "POST", path, body, &res); err != nil {
		return Resource{}, err
	}
	out := map[string]Resource{"ssh-key": res.Key.resource(), "network": res.VPC.resource(), "volume": res.Volume.resource(), "firewall": res.Firewall.resource()}[in.Kind]
	if out.ID == "" || out.ID == "0" {
		return Resource{}, errUncertain
	}
	if in.Kind == "volume" && in.Server != "" {
		id, err := strconv.ParseInt(in.Server, 10, 64)
		if err != nil {
			return out, errors.New("The volume was created but not attached: not a Droplet ID")
		}
		if _, err = d.do(ctx, "POST", "/volumes/"+out.ID+"/actions", map[string]any{"type": "attach", "droplet_id": id, "region": in.Location}, nil); err != nil {
			return out, half(err, "The volume was created but not attached")
		}
		out.Attached, out.InUse = in.Server, true
	}
	return out, nil
}

func (d *digitalocean) DeleteResource(ctx context.Context, kind, id string) error {
	path := map[string]string{"snapshot": "/snapshots/", "volume": "/volumes/", "ip": "/reserved_ips/", "firewall": "/firewalls/", "network": "/vpcs/", "ssh-key": "/account/keys/"}[kind]
	if path == "" || !doIDPattern(id) {
		return unknownAction("DigitalOcean")
	}
	status, err := d.do(ctx, "DELETE", path+id, nil, nil)
	if status == 404 {
		return nil
	}
	return err
}

func (d *digitalocean) Quotas(ctx context.Context) ([]Quota, error) {
	var acc struct {
		Account struct {
			Droplets    int `json:"droplet_limit"`
			ReservedIPs int `json:"reserved_ip_limit"`
			Volumes     int `json:"volume_limit"`
		} `json:"account"`
	}
	if _, err := d.do(ctx, "GET", "/account", nil, &acc); err != nil {
		return nil, err
	}
	out := []Quota{}
	for _, q := range []struct {
		name, path string
		most       int
	}{{"Servers", "/droplets", acc.Account.Droplets}, {"Reserved IP addresses", "/reserved_ips", acc.Account.ReservedIPs}, {"Volumes", "/volumes", acc.Account.Volumes}} {
		if q.most <= 0 {
			continue
		}
		var res struct {
			Meta struct {
				Total int `json:"total"`
			} `json:"meta"`
		}
		if _, err := d.do(ctx, "GET", q.path+"?per_page=1", nil, &res); err != nil {
			return nil, err
		}
		out = append(out, Quota{Name: q.name, Used: res.Meta.Total, Most: q.most})
	}
	return out, nil
}
