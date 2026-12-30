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

// hetzner is the Hetzner Cloud API (https://docs.hetzner.cloud) [verify
// against the current documentation before relying on it live: built
// against recorded fixtures and a fake server only].
//
// Labels carry WeManageIt's tags. Hetzner has no idempotency key for
// creating a server, so the create is found again by its wmi-op label;
// names are unique per project, which refuses a second server of the same
// name as well.
type hetzner struct{ *api }

type hzServer struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Created    string `json:"created"`
	ServerType struct {
		Name   string  `json:"name"`
		Cores  int     `json:"cores"`
		Memory float64 `json:"memory"`
		Disk   int     `json:"disk"`
	} `json:"server_type"`
	// Hetzner removed datacenter from servers on 2026-07-01; the location
	// stands on its own.
	Location struct {
		Name string `json:"name"`
	} `json:"location"`
	Rescue bool `json:"rescue_enabled"`
	Image  *struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	} `json:"image"`
	PublicNet struct {
		IPv4 *struct {
			IP string `json:"ip"`
		} `json:"ipv4"`
		IPv6 *struct {
			IP string `json:"ip"`
		} `json:"ipv6"`
	} `json:"public_net"`
	Labels     map[string]string `json:"labels"`
	Protection struct {
		Delete bool `json:"delete"`
	} `json:"protection"`
	Volumes []int64 `json:"volumes"`
}

func (s hzServer) machine() Machine {
	m := Machine{ID: strconv.FormatInt(s.ID, 10), Name: clip(s.Name, maxNameText), Status: normalStatus(s.Status),
		Type: clip(s.ServerType.Name, 64), Location: clip(s.Location.Name, 64), VCPUs: s.ServerType.Cores,
		MemoryMB: int(s.ServerType.Memory * 1024), DiskGB: s.ServerType.Disk, Tags: cleanTags(s.Labels),
		Protected: s.Protection.Delete, Volumes: len(s.Volumes), Rescue: s.Rescue}
	if s.Image != nil {
		m.Image = clip(firstNonEmpty(s.Image.Name, s.Image.Description), 64)
	}
	if s.PublicNet.IPv4 != nil {
		m.IPv4 = cleanAddress(s.PublicNet.IPv4.IP)
	}
	if s.PublicNet.IPv6 != nil {
		m.IPv6 = cleanAddress(s.PublicNet.IPv6.IP)
	}
	if t, err := time.Parse(time.RFC3339, s.Created); err == nil {
		m.Created = &t
	}
	return m
}

type hzPage struct {
	Meta struct {
		Pagination struct {
			NextPage *int `json:"next_page"`
		} `json:"pagination"`
	} `json:"meta"`
}

func (h *hetzner) Test(ctx context.Context) error {
	_, err := h.do(ctx, "GET", "/locations", nil, nil)
	return err
}

func (h *hetzner) List(ctx context.Context, tagKey, tagValue string) ([]Machine, error) {
	out := []Machine{}
	for page := 1; ; page++ {
		if page > maxPages {
			return out, errors.New("Hetzner lists more than 50 pages of servers")
		}
		q := url.Values{"page": {strconv.Itoa(page)}, "per_page": {"50"}}
		if tagKey != "" {
			q.Set("label_selector", tagKey+"="+tagValue)
		}
		var res struct {
			hzPage
			Servers []hzServer `json:"servers"`
		}
		if _, err := h.do(ctx, "GET", "/servers?"+q.Encode(), nil, &res); err != nil {
			return out, err
		}
		for _, s := range res.Servers {
			out = append(out, s.machine())
		}
		if res.Meta.Pagination.NextPage == nil || *res.Meta.Pagination.NextPage <= page {
			return out, nil
		}
	}
}

func (h *hetzner) Get(ctx context.Context, id string) (Machine, bool, error) {
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return Machine{}, false, errors.New("Not a Hetzner server ID")
	}
	var res struct {
		Server hzServer `json:"server"`
	}
	status, err := h.do(ctx, "GET", "/servers/"+id, nil, &res)
	if status == 404 {
		return Machine{}, false, nil
	}
	if err != nil {
		return Machine{}, false, err
	}
	return res.Server.machine(), true, nil
}

func (h *hetzner) Create(ctx context.Context, in CreateRequest) (Machine, error) {
	body := map[string]any{"name": in.Name, "server_type": in.Type, "location": in.Location, "image": imageRef(in.Image),
		"labels": in.Tags, "start_after_create": true, "public_net": map[string]bool{"enable_ipv4": true, "enable_ipv6": true}}
	if in.UserData != "" {
		body["user_data"] = in.UserData
	}
	if len(in.SSHKeys) > 0 {
		body["ssh_keys"] = numbers(in.SSHKeys)
	}
	if in.Firewall != "" {
		id, err := strconv.ParseInt(in.Firewall, 10, 64)
		if err != nil {
			return Machine{}, &ProviderError{Status: 400, Message: "Not a Hetzner firewall ID", Definite: true}
		}
		body["firewalls"] = []map[string]int64{{"firewall": id}}
	}
	if in.Network != "" {
		body["networks"] = numbers([]string{in.Network})
	}
	var res struct {
		Server hzServer `json:"server"`
	}
	if _, err := h.do(ctx, "POST", "/servers", body, &res); err != nil {
		return Machine{}, err
	}
	if res.Server.ID == 0 {
		return Machine{}, errUncertain
	}
	return res.Server.machine(), nil
}

func (h *hetzner) Delete(ctx context.Context, id string) error {
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return errors.New("Not a Hetzner server ID")
	}
	status, err := h.do(ctx, "DELETE", "/servers/"+id, nil, nil)
	if status == 404 {
		return nil
	}
	return err
}

// Power is POST /servers/{id}/actions/shutdown (an ACPI shutdown, so the
// system stops cleanly) or /poweron.
func (h *hetzner) Power(ctx context.Context, id, action string) error {
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return errors.New("Not a Hetzner server ID")
	}
	verb := map[string]string{"stop": "shutdown", "start": "poweron"}[action]
	if verb == "" {
		return errors.New("Unknown power action")
	}
	_, err := h.do(ctx, "POST", "/servers/"+id+"/actions/"+verb, nil, nil)
	return err
}

// Resize is POST /servers/{id}/actions/change_type with upgrade_disk
// false; Hetzner refuses it while the server runs.
func (h *hetzner) Resize(ctx context.Context, id, typ string) error {
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return errors.New("Not a Hetzner server ID")
	}
	_, err := h.do(ctx, "POST", "/servers/"+id+"/actions/change_type", map[string]any{"server_type": typ, "upgrade_disk": false}, nil)
	return err
}

func (h *hetzner) Catalog(ctx context.Context) (Catalog, error) {
	c := Catalog{Types: []ServerType{}, Locations: []Place{}, Images: []Place{}}
	var types struct {
		hzPage
		ServerTypes []struct {
			ID     int64   `json:"id"`
			Name   string  `json:"name"`
			Cores  int     `json:"cores"`
			Memory float64 `json:"memory"`
			Disk   int     `json:"disk"`
			// Deprecation and what can be ordered are told per location
			// since 2025-09-24 (the plain deprecated field is gone).
			Locations []struct {
				Name        string           `json:"name"`
				Available   *bool            `json:"available"`
				Deprecation *json.RawMessage `json:"deprecation"`
			} `json:"locations"`
			Prices []struct {
				Location     string  `json:"location"`
				PriceHourly  hzMoney `json:"price_hourly"`
				PriceMonthly hzMoney `json:"price_monthly"`
			} `json:"prices"`
		} `json:"server_types"`
	}
	if _, err := h.do(ctx, "GET", "/server_types?per_page=50", nil, &types); err != nil {
		return c, err
	}
	for _, t := range types.ServerTypes {
		st := ServerType{ID: clip(t.Name, 64), Name: clip(strings.ToUpper(t.Name), 64), VCPUs: t.Cores, MemoryMB: int(t.Memory * 1024),
			DiskGB: t.Disk, Locations: map[string]int64{}}
		closed, old := map[string]bool{}, 0
		for _, l := range t.Locations {
			if l.Deprecation != nil && string(*l.Deprecation) != "null" {
				old++
			}
			closed[l.Name] = l.Available != nil && !*l.Available
		}
		st.Deprecated = len(t.Locations) > 0 && old == len(t.Locations)
		for _, p := range t.Prices {
			if closed[p.Location] {
				// Not sold there now: no price, so nothing is created there.
				continue
			}
			if m, err := parseMicros(p.PriceMonthly.Net); err == nil && m > 0 {
				st.Locations[clip(p.Location, 64)] = m
				if st.Monthly == 0 || m > st.Monthly {
					// The highest price is the one budgets count when the
					// location is not known.
					st.Monthly = m
				}
			}
			if hr, err := parseMicros(p.PriceHourly.Net); err == nil && hr > st.Hourly {
				st.Hourly = hr
			}
		}
		if st.ID != "" {
			c.Types = append(c.Types, st)
		}
	}
	var locs struct {
		Locations []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			City        string `json:"city"`
		} `json:"locations"`
	}
	if _, err := h.do(ctx, "GET", "/locations", nil, &locs); err != nil {
		return c, err
	}
	for _, l := range locs.Locations {
		c.Locations = append(c.Locations, Place{ID: clip(l.Name, 64), Name: clip(firstNonEmpty(l.City, l.Description, l.Name), 100)})
	}
	var imgs struct {
		Images []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Status      string `json:"status"`
		} `json:"images"`
	}
	if _, err := h.do(ctx, "GET", "/images?type=system&per_page=50", nil, &imgs); err != nil {
		return c, err
	}
	for _, i := range imgs.Images {
		if i.Name != "" && (i.Status == "" || i.Status == "available") {
			c.Images = append(c.Images, Place{ID: clip(i.Name, 64), Name: clip(firstNonEmpty(i.Description, i.Name), 100)})
		}
	}
	var pricing struct {
		Pricing struct {
			Image struct {
				PerGB hzMoney `json:"price_per_gb_month"`
			} `json:"image"`
			Volume struct {
				PerGB hzMoney `json:"price_per_gb_month"`
			} `json:"volume"`
			PrimaryIPs []struct {
				Type   string `json:"type"`
				Prices []struct {
					Monthly hzMoney `json:"price_monthly"`
				} `json:"prices"`
			} `json:"primary_ips"`
		} `json:"pricing"`
	}
	if _, err := h.do(ctx, "GET", "/pricing", nil, &pricing); err != nil {
		return c, err
	}
	c.Prices = map[string]int64{}
	keep := func(name string, m hzMoney) {
		if v, err := parseMicros(m.Net); err == nil && v > c.Prices[name] {
			c.Prices[name] = v
		}
	}
	keep(priceSnapshotGB, pricing.Pricing.Image.PerGB)
	keep(priceVolumeGB, pricing.Pricing.Volume.PerGB)
	for _, p := range pricing.Pricing.PrimaryIPs {
		for _, x := range p.Prices {
			keep(priceIP, x.Monthly)
		}
	}
	return c, nil
}

// numbers are IDs as Hetzner takes them; anything else is left out.
func numbers(ids []string) []int64 {
	out := []int64{}
	for _, id := range ids {
		if n, err := strconv.ParseInt(id, 10, 64); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// hzMoney is a price as Hetzner writes it: a decimal string, net and gross.
type hzMoney struct {
	Net   string `json:"net"`
	Gross string `json:"gross"`
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
