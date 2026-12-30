package cloud

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ovh is OVHcloud Public Cloud through its OpenStack API: Keystone,
// Nova, Glance, Cinder and Neutron, as OVHcloud documents them [verify
// against a real project before relying on it live: built against the
// OpenStack API references and a fake server only]. OVHcloud's own API is
// not used, because its instances carry no tags: WeManageIt proves what is
// its own by them.
//
// The connection holds an OpenStack user of one project: the password is
// sealed, the project and the user name are options. A sign-in gives a
// token and the address of each region's services; every address must be
// OVHcloud's. IDs are written region/id, because each region is an
// installation of its own.
type ovh struct {
	*api
	opts Options
}

// ovhHosts ends the name of every service address of OVHcloud's OpenStack.
const ovhHosts = ".cloud.ovh.net"

// ovhPrices is OVHcloud's public price list, read without a sign-in: euros
// without tax, as for customers in France. Tests replace it.
var ovhPrices = "https://api.ovh.com/v1/order/catalog/public/cloud?ovhSubsidiary=FR"

func newOVH(a *api, opts Options) *ovh { return &ovh{api: a, opts: opts} }

// ovhSession is a sign-in: its token and, per region and service, an
// address. Sessions are kept in memory only.
type ovhSession struct {
	token   string
	expires time.Time
	// services is region -> service type -> address.
	services map[string]map[string]string
}

var ovhSessions = struct {
	sync.Mutex
	m map[[32]byte]*ovhSession
}{m: map[[32]byte]*ovhSession{}}

func (o *ovh) sessionKey() [32]byte {
	return sha256.Sum256([]byte(o.base + "\x00" + o.opts.Project + "\x00" + o.opts.User + "\x00" + o.token))
}

func (o *ovh) session(ctx context.Context) (*ovhSession, error) {
	key := o.sessionKey()
	ovhSessions.Lock()
	s := ovhSessions.m[key]
	ovhSessions.Unlock()
	if s != nil && time.Until(s.expires) > 5*time.Minute {
		return s, nil
	}
	body, err := json.Marshal(map[string]any{"auth": map[string]any{
		"identity": map[string]any{"methods": []string{"password"}, "password": map[string]any{"user": map[string]any{
			"name": o.opts.User, "domain": map[string]string{"id": "default"}, "password": o.token}}},
		"scope": map[string]any{"project": map[string]string{"id": o.opts.Project}}}})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", o.base+"/auth/tokens", strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "WeManageIt")
	res, err := o.client.Do(req)
	if err != nil {
		// A sign-in changes nothing, so the request behind it did not happen.
		return nil, errors.New("Could not sign in to OVHcloud: " + redact(err.Error(), o.token))
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return nil, errors.New("Could not sign in to OVHcloud")
	}
	if res.StatusCode == 401 || res.StatusCode == 403 {
		return nil, &ProviderError{Status: res.StatusCode, Message: "OVHcloud refused the OpenStack user, its password or the project", Definite: true}
	}
	if res.StatusCode != 201 && res.StatusCode != 200 {
		return nil, &ProviderError{Status: res.StatusCode, Message: "Could not sign in to OVHcloud", Definite: true}
	}
	var answer struct {
		Token struct {
			Expires string `json:"expires_at"`
			Catalog []struct {
				Type      string `json:"type"`
				Endpoints []struct {
					Interface string `json:"interface"`
					Region    string `json:"region_id"`
					URL       string `json:"url"`
				} `json:"endpoints"`
			} `json:"catalog"`
		} `json:"token"`
	}
	token := res.Header.Get("X-Subject-Token")
	if json.Unmarshal(raw, &answer) != nil || token == "" {
		return nil, errors.New("The provider's answer is not what WeManageIt expects")
	}
	s = &ovhSession{token: token, services: map[string]map[string]string{}, expires: time.Now().Add(time.Hour)}
	if t, err := time.Parse(time.RFC3339, answer.Token.Expires); err == nil {
		s.expires = t
	}
	for _, c := range answer.Token.Catalog {
		for _, e := range c.Endpoints {
			if e.Interface != "public" || !regionPattern.MatchString(e.Region) || !o.trusted(e.URL) {
				continue
			}
			if s.services[e.Region] == nil {
				s.services[e.Region] = map[string]string{}
			}
			s.services[e.Region][c.Type] = strings.TrimRight(e.URL, "/")
		}
	}
	if len(s.services) == 0 {
		return nil, errors.New("OVHcloud lists no regions for this project")
	}
	ovhSessions.Lock()
	for k, old := range ovhSessions.m {
		if time.Until(old.expires) <= 0 {
			delete(ovhSessions.m, k)
		}
	}
	ovhSessions.m[key] = s
	ovhSessions.Unlock()
	return s, nil
}

// trusted says a service's address is OVHcloud's (or, in tests, on the
// same host as the sign-in): the token goes nowhere else.
func (o *ovh) trusted(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return false
	}
	if b, err := url.Parse(o.base); err == nil && b.Host == u.Host && b.Scheme == u.Scheme {
		return true
	}
	return u.Scheme == "https" && u.Port() == "" && strings.HasSuffix(u.Hostname(), ovhHosts)
}

var (
	regionPattern  = regexp.MustCompile(`^[A-Za-z0-9-]{2,40}$`)
	ovhPartPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,80}$`)
)

// regions are the ones chosen for the connection. One that OVHcloud does
// not list now is an error: its servers would otherwise look gone.
func (o *ovh) regions(s *ovhSession) ([]string, error) {
	out := slices.Clone(o.opts.Regions)
	sort.Strings(out)
	for _, r := range out {
		if s.services[r]["compute"] == "" {
			return nil, errors.New("OVHcloud does not list the region " + clip(r, 40) + " for this project")
		}
	}
	return out, nil
}

// ovhPaths ends a service's address, where the catalog leaves its version
// out.
var ovhPaths = map[string]string{"image": "/v2", "network": "/v2.0"}

// call sends a request to one region's service. A refused token is
// dropped and asked for once more: nothing was done with it.
func (o *ovh) call(ctx context.Context, region, service, method, path string, body, out any) (int, error) {
	for again := true; ; again = false {
		s, err := o.session(ctx)
		if err != nil {
			return 0, err
		}
		base := s.services[region][service]
		if service == "volumev3" && base == "" {
			base = s.services[region]["block-storage"]
		}
		if base == "" {
			return 0, &ProviderError{Status: 404, Message: "OVHcloud has no such service in " + clip(region, 40), Definite: true}
		}
		if v := ovhPaths[service]; v != "" && !strings.HasSuffix(base, v) {
			base += v
		}
		a := *o.api
		a.base, a.token, a.header = base, s.token, "X-Auth-Token"
		status, err := a.do(ctx, method, path, body, out)
		if status == 401 && again {
			ovhSessions.Lock()
			delete(ovhSessions.m, o.sessionKey())
			ovhSessions.Unlock()
			continue
		}
		return status, err
	}
}

// split reads region/id.
func (o *ovh) split(id string) (region, item string, err error) {
	region, item, ok := strings.Cut(id, "/")
	if !ok || !regionPattern.MatchString(region) || !ovhPartPattern.MatchString(item) || strings.Trim(item, ".") == "" {
		return "", "", &ProviderError{Status: 400, Message: "Not an OVHcloud ID", Definite: true}
	}
	return region, item, nil
}

func (o *ovh) Test(ctx context.Context) error {
	s, err := o.session(ctx)
	if err != nil {
		return err
	}
	regions, err := o.regions(s)
	if err != nil {
		return err
	}
	_, err = o.call(ctx, regions[0], "compute", "GET", "/limits", nil, nil)
	return err
}

type ovhFlavor struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	VCPUs int    `json:"vcpus"`
	RAM   int    `json:"ram"`
	Disk  int    `json:"disk"`
}

func (o *ovh) flavors(ctx context.Context, region string) ([]ovhFlavor, error) {
	var res struct {
		Flavors []ovhFlavor `json:"flavors"`
	}
	_, err := o.call(ctx, region, "compute", "GET", "/flavors/detail", nil, &res)
	return res.Flavors, err
}

// ovhImage keeps an image's own properties, which Glance writes beside its
// fields.
type ovhImage map[string]any

func (i ovhImage) text(k string) string { s, _ := i[k].(string); return s }

func (o *ovh) images(ctx context.Context, region, query string) ([]ovhImage, error) {
	out := []ovhImage{}
	path := "/images?limit=200" + query
	for n := 0; n < maxPages; n++ {
		var res struct {
			Images []ovhImage `json:"images"`
			Next   string     `json:"next"`
		}
		if _, err := o.call(ctx, region, "image", "GET", path, nil, &res); err != nil {
			return out, err
		}
		out = append(out, res.Images...)
		u, err := url.Parse(res.Next)
		if res.Next == "" || err != nil || u.RawQuery == "" {
			return out, nil
		}
		path = "/images?" + u.RawQuery
	}
	return out, errors.New("OVHcloud lists more than 50 pages of images")
}

type ovhServer struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Status    string            `json:"status"`
	Created   string            `json:"created"`
	Metadata  map[string]string `json:"metadata"`
	Addresses map[string][]struct {
		Addr    string `json:"addr"`
		Version int    `json:"version"`
	} `json:"addresses"`
	Flavor struct {
		ID string `json:"id"`
	} `json:"flavor"`
	// Image is an object with an ID, or an empty string for a server that
	// starts from a volume.
	Image   json.RawMessage `json:"image"`
	Volumes []any           `json:"os-extended-volumes:volumes_attached"`
	Locked  bool            `json:"locked"`
}

func (o *ovh) machine(region string, s ovhServer, flavors map[string]ovhFlavor, images map[string]string) Machine {
	m := Machine{ID: region + "/" + clip(s.ID, 80), Name: clip(s.Name, maxNameText), Status: normalStatus(s.Status), Location: region,
		Tags: cleanTags(s.Metadata), Volumes: len(s.Volumes), Rescue: s.Status == "RESCUE", Confirm: s.Status == "VERIFY_RESIZE"}
	if f, ok := flavors[s.Flavor.ID]; ok {
		m.Type, m.VCPUs, m.MemoryMB, m.DiskGB = clip(f.Name, 64), f.VCPUs, f.RAM, f.Disk
	}
	var img struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(s.Image, &img) == nil && img.ID != "" {
		m.Image = clip(firstNonEmpty(images[img.ID], region+"/"+img.ID), 64)
	}
	names := []string{}
	for n := range s.Addresses {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		for _, a := range s.Addresses[n] {
			ip, err := netip.ParseAddr(a.Addr)
			switch {
			case err != nil || ip.IsPrivate():
			case ip.Is4() && m.IPv4 == "":
				m.IPv4 = ip.String()
			case ip.Is6() && m.IPv6 == "":
				m.IPv6 = ip.String()
			}
		}
	}
	m.Created = doTime(s.Created)
	return m
}

// names reads a region's sizes and image names, which servers name only by
// ID. Images that cannot be read leave their IDs.
func (o *ovh) names(ctx context.Context, region string) (map[string]ovhFlavor, map[string]string, error) {
	list, err := o.flavors(ctx, region)
	if err != nil {
		return nil, nil, err
	}
	flavors, images := map[string]ovhFlavor{}, map[string]string{}
	for _, f := range list {
		flavors[f.ID] = f
	}
	if imgs, err := o.images(ctx, region, "&visibility=public"); err == nil {
		for _, i := range imgs {
			images[i.text("id")] = i.text("name")
		}
	}
	return flavors, images, nil
}

func (o *ovh) List(ctx context.Context, tagKey, tagValue string) ([]Machine, error) {
	out := []Machine{}
	s, err := o.session(ctx)
	if err != nil {
		return out, err
	}
	regions, err := o.regions(s)
	if err != nil {
		return out, err
	}
	for _, region := range regions {
		servers, marker := []ovhServer{}, ""
		for n := 0; ; n++ {
			if n == maxPages {
				return out, errors.New("OVHcloud lists more than 50 pages of servers")
			}
			q := url.Values{"limit": {"200"}}
			if marker != "" {
				q.Set("marker", marker)
			}
			var res struct {
				Servers []ovhServer `json:"servers"`
			}
			if _, err := o.call(ctx, region, "compute", "GET", "/servers/detail?"+q.Encode(), nil, &res); err != nil {
				return out, err
			}
			servers = append(servers, res.Servers...)
			if len(res.Servers) < 200 {
				break
			}
			marker = res.Servers[len(res.Servers)-1].ID
		}
		servers = slices.DeleteFunc(servers, func(s ovhServer) bool {
			// OpenStack does not filter by metadata for an ordinary user.
			v, ok := s.Metadata[tagKey]
			return tagKey != "" && (!ok || v != tagValue)
		})
		if len(servers) == 0 {
			continue
		}
		flavors, images, err := o.names(ctx, region)
		if err != nil {
			return out, err
		}
		for _, x := range servers {
			out = append(out, o.machine(region, x, flavors, images))
		}
	}
	return out, nil
}

func (o *ovh) Get(ctx context.Context, id string) (Machine, bool, error) {
	region, item, err := o.split(id)
	if err != nil {
		return Machine{}, false, err
	}
	// A region that is gone from the list is an error, never a server that
	// is gone.
	s, err := o.session(ctx)
	if err != nil {
		return Machine{}, false, err
	}
	if s.services[region]["compute"] == "" {
		return Machine{}, false, errors.New("OVHcloud does not list the region " + region)
	}
	var res struct {
		Server ovhServer `json:"server"`
	}
	status, err := o.call(ctx, region, "compute", "GET", "/servers/"+item, nil, &res)
	if status == 404 {
		return Machine{}, false, nil
	}
	if err != nil {
		return Machine{}, false, err
	}
	flavors, images, err := o.names(ctx, region)
	if err != nil {
		return Machine{}, false, err
	}
	return o.machine(region, res.Server, flavors, images), true, nil
}

func definite(format string, args ...any) error {
	return &ProviderError{Status: 400, Message: fmt.Sprintf(format, args...), Definite: true}
}

func (o *ovh) flavorID(ctx context.Context, region, name string) (string, error) {
	list, err := o.flavors(ctx, region)
	if err != nil {
		return "", notSent(err)
	}
	for _, f := range list {
		if f.Name == name {
			return f.ID, nil
		}
	}
	return "", definite("OVHcloud does not sell %s in %s", clip(name, 64), region)
}

// notSent marks a failed look-up before a change: the change itself was
// never sent.
func notSent(err error) error {
	return definite("%s", clip(err.Error(), 300))
}

// imageID finds an image by name in a region, or takes a snapshot's
// region/id.
func (o *ovh) imageID(ctx context.Context, region, image string) (string, error) {
	if r, item, err := o.split(image); err == nil {
		if r != region {
			return "", definite("The snapshot is in %s, not in %s", r, region)
		}
		return item, nil
	}
	list, err := o.images(ctx, region, "&visibility=public&name="+url.QueryEscape(image))
	if err != nil {
		return "", notSent(err)
	}
	for _, i := range list {
		if i.text("name") == image && i.text("status") == "active" {
			return i.text("id"), nil
		}
	}
	return "", definite("OVHcloud has no image %s in %s", clip(image, 64), region)
}

type ovhNet struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Status   string   `json:"status"`
	External bool     `json:"router:external"`
	Shared   bool     `json:"shared"`
	Subnets  []string `json:"subnets"`
	Tags     []string `json:"tags"`
}

func (o *ovh) networks(ctx context.Context, region string) ([]ovhNet, error) {
	var res struct {
		Networks []ovhNet `json:"networks"`
	}
	_, err := o.call(ctx, region, "network", "GET", "/networks", nil, &res)
	return res.Networks, err
}

func (o *ovh) Create(ctx context.Context, in CreateRequest) (Machine, error) {
	region := in.Location
	if !regionPattern.MatchString(region) {
		return Machine{}, definite("Not an OVHcloud region")
	}
	if len(in.SSHKeys) > 1 {
		return Machine{}, definite("OVHcloud takes one SSH key for a new server")
	}
	flavor, err := o.flavorID(ctx, region, in.Type)
	if err != nil {
		return Machine{}, err
	}
	image, err := o.imageID(ctx, region, in.Image)
	if err != nil {
		return Machine{}, err
	}
	nets, err := o.networks(ctx, region)
	if err != nil {
		return Machine{}, notSent(err)
	}
	networks := []map[string]string{}
	for _, n := range nets {
		if n.External && n.Name == "Ext-Net" {
			networks = append(networks, map[string]string{"uuid": n.ID})
		}
	}
	if len(networks) == 0 {
		return Machine{}, definite("OVHcloud lists no public network in %s", region)
	}
	if in.Network != "" {
		r, id, err := o.split(in.Network)
		if err != nil || r != region {
			return Machine{}, definite("The network is not in %s", region)
		}
		networks = append(networks, map[string]string{"uuid": id})
	}
	server := map[string]any{"name": in.Name, "flavorRef": flavor, "imageRef": image, "metadata": in.Tags, "networks": networks}
	if in.UserData != "" {
		server["user_data"] = base64.StdEncoding.EncodeToString([]byte(in.UserData))
	}
	if len(in.SSHKeys) == 1 {
		server["key_name"] = in.SSHKeys[0]
	}
	if in.Firewall != "" {
		r, id, err := o.split(in.Firewall)
		if err != nil || r != region {
			return Machine{}, definite("The firewall is not in %s", region)
		}
		server["security_groups"] = []map[string]string{{"name": id}}
	}
	var res struct {
		Server struct {
			ID string `json:"id"`
		} `json:"server"`
	}
	if _, err := o.call(ctx, region, "compute", "POST", "/servers", map[string]any{"server": server}, &res); err != nil {
		return Machine{}, err
	}
	if !ovhPartPattern.MatchString(res.Server.ID) {
		return Machine{}, errUncertain
	}
	// OpenStack answers with the ID alone; the rest is read at the next
	// look.
	return Machine{ID: region + "/" + res.Server.ID, Name: in.Name, Status: "starting", Type: in.Type, Location: region, Image: in.Image, Tags: in.Tags}, nil
}

func (o *ovh) Delete(ctx context.Context, id string) error {
	region, item, err := o.split(id)
	if err != nil {
		return err
	}
	status, err := o.call(ctx, region, "compute", "DELETE", "/servers/"+item, nil, nil)
	if status == 404 && !noService(err) {
		return nil
	}
	return err
}

// noService tells a region without the service from an item that is gone.
func noService(err error) bool {
	var pe *ProviderError
	return errors.As(err, &pe) && strings.HasPrefix(pe.Message, "OVHcloud has no such service")
}

func (o *ovh) action(ctx context.Context, id string, body map[string]any) error {
	region, item, err := o.split(id)
	if err != nil {
		return err
	}
	_, err = o.call(ctx, region, "compute", "POST", "/servers/"+item+"/action", body, nil)
	return err
}

func (o *ovh) Power(ctx context.Context, id, action string) error {
	verb := map[string]string{"stop": "os-stop", "start": "os-start"}[action]
	if verb == "" {
		return errors.New("Unknown power action")
	}
	return o.action(ctx, id, map[string]any{verb: nil})
}

// Resize moves the server to another size; OpenStack then waits for a last
// word, which the next look gives (Confirm).
func (o *ovh) Resize(ctx context.Context, id, typ string) error {
	region, _, err := o.split(id)
	if err != nil {
		return err
	}
	flavor, err := o.flavorID(ctx, region, typ)
	if err != nil {
		return err
	}
	return o.action(ctx, id, map[string]any{"resize": map[string]any{"flavorRef": flavor}})
}

func (o *ovh) Confirm(ctx context.Context, id string) error {
	return o.action(ctx, id, map[string]any{"confirmResize": nil})
}

// Act: the rescue system takes the SSH key the server was created with;
// the password OpenStack answers with is not read. A rebuild keeps the
// server's first user data, whose onboarding key is spent, so the agent is
// installed by hand after it.
func (o *ovh) Act(ctx context.Context, id, action string, in ActInput) error {
	switch action {
	case "reboot":
		return o.action(ctx, id, map[string]any{"reboot": map[string]string{"type": "SOFT"}})
	case "rescue":
		return o.action(ctx, id, map[string]any{"rescue": map[string]any{}})
	case "unrescue":
		return o.action(ctx, id, map[string]any{"unrescue": nil})
	case "rebuild":
		region, _, err := o.split(id)
		if err != nil {
			return err
		}
		image, err := o.imageID(ctx, region, in.Image)
		if err != nil {
			return err
		}
		return o.action(ctx, id, map[string]any{"rebuild": map[string]any{"imageRef": image}})
	case "snapshot":
		return o.action(ctx, id, map[string]any{"createImage": map[string]any{"name": in.Name, "metadata": in.Tags}})
	}
	return unknownAction("OVHcloud")
}

// ovhPrice is OVHcloud's price list by plan code, in micros of a euro:
// an hour of a size, an hour of a gigabyte of snapshot or volume.
func (o *ovh) prices(ctx context.Context) (map[string]int64, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", ovhPrices, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "WeManageIt")
	res, err := o.client.Do(req)
	if err != nil {
		return nil, errors.New("Could not read OVHcloud's price list")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("OVHcloud's price list answered %d", res.StatusCode)
	}
	return readOVHPrices(io.LimitReader(res.Body, 64<<20))
}

// hoursInMonth turns an hourly price into a month's, as providers do.
const hoursInMonth = 730

// readOVHPrices reads the price list's add-ons one by one, because the
// whole list is large. Prices are in hundred-millionths of a euro; the
// hourly ones become a month's.
func readOVHPrices(r io.Reader) (map[string]int64, error) {
	bad := errors.New("OVHcloud's price list is not what WeManageIt expects")
	d := json.NewDecoder(r)
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, bad
	}
	out := map[string]int64{}
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return nil, bad
		}
		if k != "addons" {
			var skip json.RawMessage
			if d.Decode(&skip) != nil {
				return nil, bad
			}
			continue
		}
		if t, err := d.Token(); err != nil || t != json.Delim('[') {
			return nil, bad
		}
		for d.More() {
			var a struct {
				PlanCode string `json:"planCode"`
				Pricings []struct {
					Price        int64  `json:"price"`
					IntervalUnit string `json:"intervalUnit"`
				} `json:"pricings"`
			}
			if d.Decode(&a) != nil {
				return nil, bad
			}
			if len(out) >= 20000 || !strings.Contains(a.PlanCode, "consumption") && !strings.HasPrefix(a.PlanCode, "volume.") && !strings.HasPrefix(a.PlanCode, "snapshot") && !strings.HasPrefix(a.PlanCode, "publiccloud-") {
				continue
			}
			for _, p := range a.Pricings {
				if p.Price > 0 && p.Price < 1e13 {
					out[a.PlanCode] = max(out[a.PlanCode], p.Price*hoursInMonth/100)
				}
			}
		}
		if _, err := d.Token(); err != nil {
			return nil, bad
		}
	}
	if len(out) == 0 {
		return nil, bad
	}
	return out, nil
}

// ovhMonthly is a size's month at a region. Local Zones and regions with
// three availability zones have prices of their own under names that are
// not documented, so there the dearest listed one is taken: the estimate
// may be high, never low.
func ovhMonthly(prices map[string]int64, flavor, region string) int64 {
	plan := flavor + ".consumption"
	if !strings.HasPrefix(region, "EU-") && !strings.Contains(region, "-LZ-") {
		return prices[plan]
	}
	most := int64(0)
	for k, p := range prices {
		if k == plan || strings.HasPrefix(k, plan+".") {
			most = max(most, p)
		}
	}
	return most
}

func (o *ovh) Catalog(ctx context.Context) (Catalog, error) {
	c := Catalog{Types: []ServerType{}, Locations: []Place{}, Images: []Place{}, Prices: map[string]int64{}}
	s, err := o.session(ctx)
	if err != nil {
		return c, err
	}
	prices, err := o.prices(ctx)
	if err != nil {
		return c, err
	}
	types, images := map[string]*ServerType{}, map[string]bool{}
	regions, err := o.regions(s)
	if err != nil {
		return c, err
	}
	for _, region := range regions {
		c.Locations = append(c.Locations, Place{ID: region, Name: region})
		flavors, err := o.flavors(ctx, region)
		if err != nil {
			return c, err
		}
		for _, f := range flavors {
			// Windows sizes carry a licence; the agent needs Linux here.
			if f.Name == "" || strings.HasPrefix(f.Name, "win-") || strings.HasSuffix(f.Name, "-flex") {
				continue
			}
			t := types[f.Name]
			if t == nil {
				t = &ServerType{ID: clip(f.Name, 64), Name: clip(strings.ToUpper(f.Name), 64), VCPUs: f.VCPUs, MemoryMB: f.RAM, DiskGB: f.Disk, Locations: map[string]int64{}}
				types[f.Name] = t
			}
			if m := ovhMonthly(prices, f.Name, region); m > 0 {
				t.Locations[region] = m
				if m > t.Monthly {
					t.Monthly, t.Hourly = m, m/hoursInMonth
				}
			}
		}
		imgs, err := o.images(ctx, region, "&visibility=public")
		if err != nil {
			return c, err
		}
		for _, i := range imgs {
			if n := i.text("name"); n != "" && i.text("status") == "active" && !strings.Contains(n, "Windows") {
				images[clip(n, 64)] = true
			}
		}
	}
	for _, t := range types {
		c.Types = append(c.Types, *t)
	}
	sort.Slice(c.Types, func(i, j int) bool { return c.Types[i].ID < c.Types[j].ID })
	for n := range images {
		c.Images = append(c.Images, Place{ID: n, Name: n})
	}
	sort.Slice(c.Images, func(i, j int) bool { return c.Images[i].ID < c.Images[j].ID })
	for name, prefixes := range map[string][]string{
		priceSnapshotGB: {"snapshot.consumption", "publiccloud-snapshot"},
		priceVolumeGB:   {"volume.classic.consumption", "publiccloud-volume-classic"},
		priceIP:         {"publiccloud-floatingip", "floatingip"},
	} {
		for plan, p := range prices {
			for _, x := range prefixes {
				if strings.HasPrefix(plan, x) {
					c.Prices[name] = max(c.Prices[name], p)
				}
			}
		}
	}
	return c, nil
}

func (o *ovh) Quotas(ctx context.Context) ([]Quota, error) {
	s, err := o.session(ctx)
	if err != nil {
		return nil, err
	}
	out := []Quota{}
	regions, err := o.regions(s)
	if err != nil {
		return nil, err
	}
	for _, region := range regions {
		var res struct {
			Limits struct {
				Absolute struct {
					Servers     int `json:"maxTotalInstances"`
					ServersUsed int `json:"totalInstancesUsed"`
					Cores       int `json:"maxTotalCores"`
					CoresUsed   int `json:"totalCoresUsed"`
					RAM         int `json:"maxTotalRAMSize"`
					RAMUsed     int `json:"totalRAMUsed"`
				} `json:"absolute"`
			} `json:"limits"`
		}
		if _, err := o.call(ctx, region, "compute", "GET", "/limits", nil, &res); err != nil {
			return nil, err
		}
		a := res.Limits.Absolute
		for _, q := range []Quota{{"Servers in " + region, a.ServersUsed, a.Servers}, {"vCPUs in " + region, a.CoresUsed, a.Cores}, {"Memory (GB) in " + region, a.RAMUsed / 1024, a.RAM / 1024}} {
			// A limit below zero is none.
			if q.Most > 0 {
				out = append(out, q)
			}
		}
	}
	return out, nil
}

func portRange(ports string) (int, int) {
	if ports == "" {
		return 1, 65535
	}
	a, b, both := strings.Cut(ports, "-")
	from, _ := strconv.Atoi(a)
	if !both {
		return from, from
	}
	to, _ := strconv.Atoi(b)
	return from, to
}
