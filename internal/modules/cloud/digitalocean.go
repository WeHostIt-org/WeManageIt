package cloud

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// digitalocean is the DigitalOcean API (https://docs.digitalocean.com/reference/api/)
// [verify against the current documentation before relying on it live:
// built against recorded fixtures and a fake server only].
//
// Tags are plain strings, so WeManageIt's tags are written key:value.
// DigitalOcean has no idempotency key for creating a Droplet and allows
// duplicate names, so the create is found again only by its wmi-op tag.
// It has no delete protection of its own: WeManageIt's Protected flag is
// the only one.
type digitalocean struct{ *api }

type doDroplet struct {
	ID        int64    `json:"id"`
	Name      string   `json:"name"`
	Status    string   `json:"status"`
	VCPUs     int      `json:"vcpus"`
	Memory    int      `json:"memory"`
	Disk      int      `json:"disk"`
	SizeSlug  string   `json:"size_slug"`
	CreatedAt string   `json:"created_at"`
	Tags      []string `json:"tags"`
	VolumeIDs []string `json:"volume_ids"`
	Region    struct {
		Slug string `json:"slug"`
	} `json:"region"`
	Image struct {
		Slug string `json:"slug"`
		Name string `json:"name"`
	} `json:"image"`
	Size struct {
		PriceMonthly float64 `json:"price_monthly"`
	} `json:"size"`
	Networks struct {
		V4 []struct {
			IP   string `json:"ip_address"`
			Type string `json:"type"`
		} `json:"v4"`
		V6 []struct {
			IP   string `json:"ip_address"`
			Type string `json:"type"`
		} `json:"v6"`
	} `json:"networks"`
}

func (d doDroplet) machine() Machine {
	tags := map[string]string{}
	for _, t := range d.Tags {
		k, v, _ := strings.Cut(t, ":")
		tags[k] = v
	}
	m := Machine{ID: strconv.FormatInt(d.ID, 10), Name: clip(d.Name, maxNameText), Status: normalStatus(d.Status),
		Type: clip(d.SizeSlug, 64), Location: clip(d.Region.Slug, 64), Image: clip(firstNonEmpty(d.Image.Slug, d.Image.Name), 64),
		VCPUs: d.VCPUs, MemoryMB: d.Memory, DiskGB: d.Disk, Tags: cleanTags(tags), Volumes: len(d.VolumeIDs),
		Monthly: int64(d.Size.PriceMonthly*1e6 + 0.5)}
	for _, n := range d.Networks.V4 {
		if n.Type == "public" {
			m.IPv4 = cleanAddress(n.IP)
		}
	}
	for _, n := range d.Networks.V6 {
		if n.Type == "public" {
			m.IPv6 = cleanAddress(n.IP)
		}
	}
	if t, err := time.Parse(time.RFC3339, d.CreatedAt); err == nil {
		m.Created = &t
	}
	return m
}

var doTagPattern = regexp.MustCompile(`^[A-Za-z0-9_:-]{1,255}$`)

// doTag writes a WeManageIt tag as DigitalOcean accepts it.
func doTag(k, v string) string { return k + ":" + v }

type doLinks struct {
	Links struct {
		Pages struct {
			Next string `json:"next"`
		} `json:"pages"`
	} `json:"links"`
}

func (d *digitalocean) Test(ctx context.Context) error {
	_, err := d.do(ctx, "GET", "/regions?per_page=1", nil, nil)
	return err
}

func (d *digitalocean) List(ctx context.Context, tagKey, tagValue string) ([]Machine, error) {
	out := []Machine{}
	for page := 1; ; page++ {
		if page > maxPages {
			return out, errors.New("DigitalOcean lists more than 50 pages of Droplets")
		}
		q := url.Values{"page": {strconv.Itoa(page)}, "per_page": {"100"}}
		if tagKey != "" {
			q.Set("tag_name", doTag(tagKey, tagValue))
		}
		var res struct {
			doLinks
			Droplets []doDroplet `json:"droplets"`
		}
		if _, err := d.do(ctx, "GET", "/droplets?"+q.Encode(), nil, &res); err != nil {
			return out, err
		}
		for _, x := range res.Droplets {
			out = append(out, x.machine())
		}
		if res.Links.Pages.Next == "" || len(res.Droplets) == 0 {
			return out, nil
		}
	}
}

func (d *digitalocean) Get(ctx context.Context, id string) (Machine, bool, error) {
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return Machine{}, false, errors.New("Not a Droplet ID")
	}
	var res struct {
		Droplet doDroplet `json:"droplet"`
	}
	status, err := d.do(ctx, "GET", "/droplets/"+id, nil, &res)
	if status == 404 {
		return Machine{}, false, nil
	}
	if err != nil {
		return Machine{}, false, err
	}
	return res.Droplet.machine(), true, nil
}

func (d *digitalocean) Create(ctx context.Context, in CreateRequest) (Machine, error) {
	tags := []string{}
	for k, v := range in.Tags {
		t := doTag(k, v)
		if !doTagPattern.MatchString(t) {
			return Machine{}, &ProviderError{Status: 400, Message: "A tag DigitalOcean would refuse", Definite: true}
		}
		tags = append(tags, t)
	}
	body := map[string]any{"name": in.Name, "region": in.Location, "size": in.Type, "image": imageRef(in.Image), "tags": tags, "ipv6": true}
	if in.UserData != "" {
		body["user_data"] = in.UserData
	}
	if len(in.SSHKeys) > 0 {
		body["ssh_keys"] = in.SSHKeys
	}
	if in.Network != "" {
		body["vpc_uuid"] = in.Network
	}
	if in.Firewall != "" {
		// A firewall covers the Droplets that carry its tag, so the new one
		// is behind it from its first boot.
		if err := d.coverTag(ctx, in.Firewall); err != nil {
			return Machine{}, &ProviderError{Status: 400, Message: "The firewall could not be put on the new server: " + err.Error(), Definite: true}
		}
		body["tags"] = append(tags, firewallTag(in.Firewall))
	}
	var res struct {
		Droplet doDroplet `json:"droplet"`
	}
	if _, err := d.do(ctx, "POST", "/droplets", body, &res); err != nil {
		return Machine{}, err
	}
	if res.Droplet.ID == 0 {
		return Machine{}, errUncertain
	}
	return res.Droplet.machine(), nil
}

func (d *digitalocean) Delete(ctx context.Context, id string) error {
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return errors.New("Not a Droplet ID")
	}
	status, err := d.do(ctx, "DELETE", "/droplets/"+id, nil, nil)
	if status == 404 {
		return nil
	}
	return err
}

// Power is POST /droplets/{id}/actions with type shutdown (a clean
// shutdown) or power_on.
func (d *digitalocean) Power(ctx context.Context, id, action string) error {
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return errors.New("Not a Droplet ID")
	}
	verb := map[string]string{"stop": "shutdown", "start": "power_on"}[action]
	if verb == "" {
		return errors.New("Unknown power action")
	}
	_, err := d.do(ctx, "POST", "/droplets/"+id+"/actions", map[string]any{"type": verb}, nil)
	return err
}

// Resize is POST /droplets/{id}/actions with type resize and disk false,
// so the Droplet can be resized back; DigitalOcean refuses it while the
// Droplet runs.
func (d *digitalocean) Resize(ctx context.Context, id, typ string) error {
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return errors.New("Not a Droplet ID")
	}
	_, err := d.do(ctx, "POST", "/droplets/"+id+"/actions", map[string]any{"type": "resize", "size": typ, "disk": false}, nil)
	return err
}

func (d *digitalocean) Catalog(ctx context.Context) (Catalog, error) {
	c := Catalog{Types: []ServerType{}, Locations: []Place{}, Images: []Place{}}
	var sizes struct {
		Sizes []struct {
			Slug         string  `json:"slug"`
			Description  string  `json:"description"`
			VCPUs        int     `json:"vcpus"`
			Memory       int     `json:"memory"`
			Disk         int     `json:"disk"`
			PriceMonthly float64 `json:"price_monthly"`
			PriceHourly  float64 `json:"price_hourly"`
			Available    bool    `json:"available"`
		} `json:"sizes"`
	}
	if _, err := d.do(ctx, "GET", "/sizes?per_page=200", nil, &sizes); err != nil {
		return c, err
	}
	for _, s := range sizes.Sizes {
		if s.Slug == "" {
			continue
		}
		c.Types = append(c.Types, ServerType{ID: clip(s.Slug, 64), Name: clip(firstNonEmpty(s.Description, s.Slug)+" "+s.Slug, 100),
			VCPUs: s.VCPUs, MemoryMB: s.Memory, DiskGB: s.Disk, Deprecated: !s.Available,
			Monthly: int64(s.PriceMonthly*1e6 + 0.5), Hourly: int64(s.PriceHourly*1e6 + 0.5)})
	}
	var regions struct {
		Regions []struct {
			Slug      string `json:"slug"`
			Name      string `json:"name"`
			Available bool   `json:"available"`
		} `json:"regions"`
	}
	if _, err := d.do(ctx, "GET", "/regions?per_page=200", nil, &regions); err != nil {
		return c, err
	}
	for _, r := range regions.Regions {
		if r.Available && r.Slug != "" {
			c.Locations = append(c.Locations, Place{ID: clip(r.Slug, 64), Name: clip(r.Name, 100)})
		}
	}
	var images struct {
		Images []struct {
			Slug         string `json:"slug"`
			Name         string `json:"name"`
			Distribution string `json:"distribution"`
		} `json:"images"`
	}
	if _, err := d.do(ctx, "GET", "/images?type=distribution&per_page=200", nil, &images); err != nil {
		return c, err
	}
	for _, i := range images.Images {
		if i.Slug != "" {
			c.Images = append(c.Images, Place{ID: clip(i.Slug, 64), Name: clip(strings.TrimSpace(i.Distribution+" "+i.Name), 100)})
		}
	}
	// DigitalOcean has no call for these prices: they are the published
	// ones, in dollars (snapshots 0.06 and volumes 0.10 a gigabyte, 5 for a
	// reserved address no Droplet uses).
	c.Prices = map[string]int64{priceSnapshotGB: 60_000, priceVolumeGB: 100_000, priceIP: 5_000_000}
	return c, nil
}
