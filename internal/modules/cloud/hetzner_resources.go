package cloud

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// FirewallRule is one thing a firewall lets in; everything else that comes
// in is refused, and everything that goes out is allowed.
type FirewallRule struct {
	// Protocol is tcp, udp or icmp; Ports is one port, a range such as
	// 27000-27100, or empty for every port (and for icmp).
	Protocol string `json:"protocol"`
	Ports    string `json:"ports"`
	// Sources are addresses or networks; empty is everywhere.
	Sources     []string `json:"sources"`
	Description string   `json:"description"`
}

var everywhere = []string{"0.0.0.0/0", "::/0"}

func (r FirewallRule) from() []string {
	if len(r.Sources) == 0 {
		return everywhere
	}
	return r.Sources
}

// pollEvery is how long an adapter waits between looks at an action it has
// to see finished before the next; tests shorten it.
var pollEvery = 2 * time.Second

// until looks up to 20 times whether something is so.
func until(ctx context.Context, done func(context.Context) (bool, error)) error {
	for i := 0; i < 20; i++ {
		ok, err := done(ctx)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pollEvery):
		}
	}
	return errors.New("the provider has not finished yet")
}

func hzID(id string) (int64, error) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return 0, &ProviderError{Status: 400, Message: "Not a Hetzner ID", Definite: true}
	}
	return n, nil
}

// imageRef is an image as Hetzner and DigitalOcean take it: a name, or the
// number of a snapshot.
func imageRef(image string) any {
	if n, err := strconv.ParseInt(image, 10, 64); err == nil {
		return n
	}
	return image
}

type hzAction struct {
	Action struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	} `json:"action"`
}

// act makes one action on a server; with wait it returns once Hetzner has
// finished it, because the server is locked until then.
func (h *hetzner) act(ctx context.Context, id, verb string, body any, wait bool) error {
	var res hzAction
	if _, err := h.do(ctx, "POST", "/servers/"+id+"/actions/"+verb, body, &res); err != nil || !wait || res.Action.ID == 0 || res.Action.Status == "success" {
		return err
	}
	return until(ctx, func(ctx context.Context) (bool, error) {
		var now hzAction
		// Read past the cache: the answer changes from one look to the next.
		if _, err := h.send(ctx, "GET", "/actions/"+strconv.FormatInt(res.Action.ID, 10), nil, &now); err != nil {
			return false, err
		}
		if now.Action.Status == "error" {
			return false, errors.New("Hetzner could not finish " + strings.ReplaceAll(verb, "_", " "))
		}
		return now.Action.Status == "success", nil
	})
}

// Act: a reboot asks the system to restart. Rescue enables the rescue
// system for the given SSH keys and resets the server into it; the root
// password Hetzner answers with is not read. Rebuild installs an image
// again, with new user data.
func (h *hetzner) Act(ctx context.Context, id, action string, in ActInput) error {
	if _, err := hzID(id); err != nil {
		return err
	}
	switch action {
	case "reboot":
		return h.act(ctx, id, "reboot", nil, false)
	case "rescue":
		if err := h.act(ctx, id, "enable_rescue", map[string]any{"type": "linux64", "ssh_keys": numbers(in.SSHKeys)}, true); err != nil {
			return err
		}
		return half(h.act(ctx, id, "reset", nil, false), "The rescue system is on, but the server did not restart into it")
	case "unrescue":
		// Hetzner turns the rescue system off by itself once it has booted,
		// and then refuses to turn it off again: only the restart matters.
		var pe *ProviderError
		if err := h.act(ctx, id, "disable_rescue", nil, true); err != nil && !(errors.As(err, &pe) && pe.Definite) {
			return err
		}
		return h.act(ctx, id, "reset", nil, false)
	case "rebuild":
		body := map[string]any{"image": imageRef(in.Image)}
		if in.UserData != "" {
			body["user_data"] = in.UserData
		}
		return h.act(ctx, id, "rebuild", body, false)
	case "snapshot":
		return h.act(ctx, id, "create_image", map[string]any{"type": "snapshot", "description": in.Name, "labels": in.Tags}, false)
	}
	return unknownAction("Hetzner")
}

// half says what a two-step action got done when its second step failed.
func half(err error, done string) error {
	if err == nil {
		return nil
	}
	return errors.New(done + ": " + err.Error())
}

func (h *hetzner) each(ctx context.Context, path string, page func(ctx context.Context, path string) (*int, error)) error {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	for n := 1; ; {
		if n > maxPages {
			return errors.New("Hetzner lists more than 50 pages")
		}
		next, err := page(ctx, path+sep+url.Values{"page": {strconv.Itoa(n)}, "per_page": {"50"}}.Encode())
		if err != nil {
			return err
		}
		if next == nil || *next <= n {
			return nil
		}
		n = *next
	}
}

type hzResource struct {
	ID          int64             `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Status      string            `json:"status"`
	Created     string            `json:"created"`
	Labels      map[string]string `json:"labels"`
	Protection  struct {
		Delete bool `json:"delete"`
	} `json:"protection"`
	Location *struct {
		Name string `json:"name"`
	} `json:"location"`
	HomeLocation *struct {
		Name string `json:"name"`
	} `json:"home_location"`
	// A snapshot's.
	ImageSize   *float64 `json:"image_size"`
	CreatedFrom *struct {
		ID int64 `json:"id"`
	} `json:"created_from"`
	// A volume's (server, size) and an address's (ip, assignee_id, server).
	Size       float64 `json:"size"`
	Server     *int64  `json:"server"`
	IP         string  `json:"ip"`
	AssigneeID *int64  `json:"assignee_id"`
	// A firewall's, a network's and a key's.
	Rules       []any   `json:"rules"`
	AppliedTo   []any   `json:"applied_to"`
	IPRange     string  `json:"ip_range"`
	Servers     []int64 `json:"servers"`
	Fingerprint string  `json:"fingerprint"`
}

func (x hzResource) resource(kind, prefix string) Resource {
	r := Resource{Kind: kind, ID: prefix + strconv.FormatInt(x.ID, 10), Name: clip(firstNonEmpty(x.Name, x.Description), maxNameText),
		Status: clip(x.Status, 32), Tags: cleanTags(x.Labels), Protected: x.Protection.Delete}
	if x.Location != nil {
		r.Location = clip(x.Location.Name, 64)
	} else if x.HomeLocation != nil {
		r.Location = clip(x.HomeLocation.Name, 64)
	}
	if t, err := time.Parse(time.RFC3339, x.Created); err == nil {
		r.Created = &t
	}
	holder := func(id *int64) {
		if id != nil && *id != 0 {
			r.Attached, r.InUse = strconv.FormatInt(*id, 10), true
		}
	}
	switch kind {
	case "snapshot":
		r.Name = clip(firstNonEmpty(x.Description, x.Name), maxNameText)
		if x.ImageSize != nil {
			r.SizeGB = *x.ImageSize
		}
		if x.CreatedFrom != nil {
			r.Attached = strconv.FormatInt(x.CreatedFrom.ID, 10)
		}
	case "volume":
		r.SizeGB = x.Size
		holder(x.Server)
	case "ip":
		r.Detail = cleanAddress(x.IP)
		holder(x.Server)
		holder(x.AssigneeID)
	case "firewall":
		r.Detail, r.InUse = count(len(x.Rules), "rule"), len(x.AppliedTo) > 0
	case "network":
		r.Detail, r.InUse = cleanAddress(x.IPRange), len(x.Servers) > 0
	case "ssh-key":
		r.Detail = clip(x.Fingerprint, 100)
	}
	return r
}

// count is "1 rule" or "3 rules".
func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return strconv.Itoa(n) + " " + what + "s"
}

// hzKinds are Hetzner's lists behind each kind. An address is a primary or
// a floating one, which its ID says.
var hzKinds = []struct{ kind, path, prefix string }{
	{"snapshot", "images", ""}, {"volume", "volumes", ""}, {"ip", "primary_ips", "primary-"}, {"ip", "floating_ips", "floating-"},
	{"firewall", "firewalls", ""}, {"network", "networks", ""}, {"ssh-key", "ssh_keys", ""},
}

func (h *hetzner) Resources(ctx context.Context) ([]Resource, error) {
	out := []Resource{}
	for _, k := range hzKinds {
		path := "/" + k.path
		if k.kind == "snapshot" {
			path += "?type=snapshot"
		}
		if err := h.each(ctx, path, func(ctx context.Context, path string) (*int, error) {
			var res struct {
				hzPage
				Images      []hzResource `json:"images"`
				Volumes     []hzResource `json:"volumes"`
				PrimaryIPs  []hzResource `json:"primary_ips"`
				FloatingIPs []hzResource `json:"floating_ips"`
				Firewalls   []hzResource `json:"firewalls"`
				Networks    []hzResource `json:"networks"`
				SSHKeys     []hzResource `json:"ssh_keys"`
			}
			if _, err := h.do(ctx, "GET", path, nil, &res); err != nil {
				return nil, err
			}
			for _, list := range [][]hzResource{res.Images, res.Volumes, res.PrimaryIPs, res.FloatingIPs, res.Firewalls, res.Networks, res.SSHKeys} {
				for _, x := range list {
					out = append(out, x.resource(k.kind, k.prefix))
				}
			}
			return res.Meta.Pagination.NextPage, nil
		}); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (h *hetzner) CreateResource(ctx context.Context, in ResourceRequest) (Resource, error) {
	body := map[string]any{"name": in.Name, "labels": in.Tags}
	path := ""
	switch in.Kind {
	case "ssh-key":
		path, body["public_key"] = "ssh_keys", in.PublicKey
	case "firewall":
		rules := []map[string]any{}
		for _, r := range in.Rules {
			x := map[string]any{"direction": "in", "protocol": r.Protocol, "source_ips": r.from(), "description": r.Description}
			if r.Protocol != "icmp" {
				x["port"] = firstNonEmpty(r.Ports, "any")
			}
			rules = append(rules, x)
		}
		path, body["rules"] = "firewalls", rules
	case "network":
		zone := in.Location
		if zone == "" {
			zone = "eu-central"
		}
		path, body["ip_range"] = "networks", in.Range
		body["subnets"] = []map[string]any{{"type": "cloud", "ip_range": in.Range, "network_zone": zone}}
	case "volume":
		path, body["size"], body["format"] = "volumes", in.SizeGB, "ext4"
		if in.Server != "" {
			id, err := hzID(in.Server)
			if err != nil {
				return Resource{}, err
			}
			body["server"], body["automount"] = id, true
		} else {
			body["location"] = in.Location
		}
	default:
		return Resource{}, unknownAction("Hetzner")
	}
	var res struct {
		Volume   hzResource `json:"volume"`
		Firewall hzResource `json:"firewall"`
		Network  hzResource `json:"network"`
		SSHKey   hzResource `json:"ssh_key"`
	}
	if _, err := h.do(ctx, "POST", "/"+path, body, &res); err != nil {
		return Resource{}, err
	}
	x := map[string]hzResource{"volume": res.Volume, "firewall": res.Firewall, "network": res.Network, "ssh-key": res.SSHKey}[in.Kind]
	if x.ID == 0 {
		return Resource{}, errUncertain
	}
	return x.resource(in.Kind, ""), nil
}

func (h *hetzner) DeleteResource(ctx context.Context, kind, id string) error {
	for _, k := range hzKinds {
		if k.kind != kind || !strings.HasPrefix(id, k.prefix) {
			continue
		}
		n, err := hzID(strings.TrimPrefix(id, k.prefix))
		if err != nil {
			return err
		}
		status, err := h.do(ctx, "DELETE", "/"+k.path+"/"+strconv.FormatInt(n, 10), nil, nil)
		if status == 404 {
			return nil
		}
		return err
	}
	return unknownAction("Hetzner")
}

// Quotas: Hetzner has no call for a project's limits; an administrator
// types the server limit on the connection.
func (h *hetzner) Quotas(context.Context) ([]Quota, error) { return nil, nil }
