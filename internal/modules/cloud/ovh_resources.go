package cloud

import (
	"context"
	"net/netip"
	"strings"
)

type ovhVolume struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Size        float64           `json:"size"`
	Status      string            `json:"status"`
	CreatedAt   string            `json:"created_at"`
	Metadata    map[string]string `json:"metadata"`
	Attachments []struct {
		ServerID string `json:"server_id"`
	} `json:"attachments"`
}

func (v ovhVolume) resource(region string) Resource {
	r := Resource{Kind: "volume", ID: region + "/" + clip(v.ID, 80), Name: clip(v.Name, maxNameText), Location: region, SizeGB: v.Size,
		Status: clip(v.Status, 32), Tags: cleanTags(v.Metadata), InUse: v.Status != "available"}
	// OpenStack writes this time without a zone; it is UTC.
	r.Created = doTime(strings.TrimSuffix(strings.Split(v.CreatedAt, ".")[0], "Z") + "Z")
	if len(v.Attachments) > 0 {
		r.Attached, r.InUse = region+"/"+clip(v.Attachments[0].ServerID, 80), true
	}
	return r
}

type ovhGroup struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Rules []struct {
		Direction string `json:"direction"`
	} `json:"security_group_rules"`
}

func (g ovhGroup) resource(region string) Resource {
	n := 0
	for _, r := range g.Rules {
		if r.Direction == "ingress" {
			n++
		}
	}
	// OpenStack does not say here which servers a security group covers; it
	// refuses to delete one that is in use.
	return Resource{Kind: "firewall", ID: region + "/" + clip(g.ID, 80), Name: clip(g.Name, maxNameText), Location: region, Detail: count(n, "rule"),
		Protected: g.Name == "default", InUse: g.Name == "default", Tags: map[string]string{}}
}

func (o *ovh) Resources(ctx context.Context) ([]Resource, error) {
	out := []Resource{}
	s, err := o.session(ctx)
	if err != nil {
		return out, err
	}
	regions, err := o.regions(s)
	if err != nil {
		return out, err
	}
	for _, region := range regions {
		images, err := o.images(ctx, region, "&visibility=private")
		if err != nil {
			return out, err
		}
		for _, i := range images {
			tags := map[string]string{}
			for k, v := range i {
				if t, ok := v.(string); ok && strings.HasPrefix(k, "wmi-") {
					tags[k] = t
				}
			}
			size, _ := i["size"].(float64)
			r := Resource{Kind: "snapshot", ID: region + "/" + clip(i.text("id"), 80), Name: clip(i.text("name"), maxNameText), Location: region,
				SizeGB: size / (1 << 30), Status: clip(i.text("status"), 32), Tags: cleanTags(tags), Created: doTime(i.text("created_at"))}
			r.Protected, _ = i["protected"].(bool)
			if from := i.text("instance_uuid"); ovhPartPattern.MatchString(from) {
				r.Attached = region + "/" + from
			}
			if r.Status == "active" {
				r.Status = "available"
			}
			out = append(out, r)
		}
		var volumes struct {
			Volumes []ovhVolume `json:"volumes"`
		}
		if _, err := o.call(ctx, region, "volumev3", "GET", "/volumes/detail", nil, &volumes); err != nil && !noService(err) {
			return out, err
		}
		for _, v := range volumes.Volumes {
			out = append(out, v.resource(region))
		}
		var ips struct {
			IPs []struct {
				ID     string `json:"id"`
				IP     string `json:"floating_ip_address"`
				PortID string `json:"port_id"`
				Status string `json:"status"`
			} `json:"floatingips"`
		}
		if _, err := o.call(ctx, region, "network", "GET", "/floatingips", nil, &ips); err != nil {
			return out, err
		}
		for _, a := range ips.IPs {
			out = append(out, Resource{Kind: "ip", ID: region + "/" + clip(a.ID, 80), Name: cleanAddress(a.IP), Detail: cleanAddress(a.IP), Location: region,
				Status: clip(strings.ToLower(a.Status), 32), InUse: a.PortID != "", Tags: map[string]string{}})
		}
		var groups struct {
			Groups []ovhGroup `json:"security_groups"`
		}
		if _, err := o.call(ctx, region, "network", "GET", "/security-groups", nil, &groups); err != nil {
			return out, err
		}
		for _, g := range groups.Groups {
			out = append(out, g.resource(region))
		}
		nets, err := o.networks(ctx, region)
		if err != nil {
			return out, err
		}
		for _, n := range nets {
			if !n.External && !n.Shared {
				out = append(out, Resource{Kind: "network", ID: region + "/" + clip(n.ID, 80), Name: clip(n.Name, maxNameText), Location: region,
					Detail: count(len(n.Subnets), "subnet"), Status: clip(strings.ToLower(n.Status), 32), Tags: map[string]string{}})
			}
		}
		var keys struct {
			Keys []struct {
				Key struct {
					Name        string `json:"name"`
					Fingerprint string `json:"fingerprint"`
				} `json:"keypair"`
			} `json:"keypairs"`
		}
		if _, err := o.call(ctx, region, "compute", "GET", "/os-keypairs", nil, &keys); err != nil {
			return out, err
		}
		for _, k := range keys.Keys {
			out = append(out, Resource{Kind: "ssh-key", ID: region + "/" + clip(k.Key.Name, 80), Name: clip(k.Key.Name, maxNameText), Location: region,
				Detail: clip(k.Key.Fingerprint, 100), Tags: map[string]string{}})
		}
	}
	return out, nil
}

func (o *ovh) CreateResource(ctx context.Context, in ResourceRequest) (Resource, error) {
	region := in.Location
	if !regionPattern.MatchString(region) {
		return Resource{}, definite("Choose a region: OVHcloud keeps this per region")
	}
	switch in.Kind {
	case "ssh-key":
		if !ovhPartPattern.MatchString(in.Name) {
			return Resource{}, definite("An OVHcloud key's name has letters, digits, dots, dashes and underscores")
		}
		var res struct {
			Key struct {
				Name        string `json:"name"`
				Fingerprint string `json:"fingerprint"`
			} `json:"keypair"`
		}
		if _, err := o.call(ctx, region, "compute", "POST", "/os-keypairs", map[string]any{"keypair": map[string]string{"name": in.Name, "public_key": in.PublicKey}}, &res); err != nil {
			return Resource{}, err
		}
		return Resource{Kind: "ssh-key", ID: region + "/" + in.Name, Name: in.Name, Location: region, Detail: clip(res.Key.Fingerprint, 100), Tags: map[string]string{}}, nil
	case "firewall":
		var res struct {
			Group ovhGroup `json:"security_group"`
		}
		if _, err := o.call(ctx, region, "network", "POST", "/security-groups", map[string]any{"security_group": map[string]string{"name": in.Name, "description": "Created by WeManageIt"}}, &res); err != nil {
			return Resource{}, err
		}
		if !ovhPartPattern.MatchString(res.Group.ID) {
			return Resource{}, errUncertain
		}
		n := 0
		for _, r := range in.Rules {
			for _, from := range r.from() {
				p, err := netip.ParsePrefix(from)
				if err != nil {
					return res.Group.resource(region), definite("The firewall was created without all its rules: %s is not a network", clip(from, 60))
				}
				x := map[string]any{"security_group_id": res.Group.ID, "direction": "ingress", "ethertype": "IPv4", "protocol": r.Protocol,
					"remote_ip_prefix": from, "description": r.Description}
				if p.Addr().Is6() {
					x["ethertype"] = "IPv6"
					if r.Protocol == "icmp" {
						x["protocol"] = "ipv6-icmp"
					}
				}
				if r.Protocol != "icmp" {
					x["port_range_min"], x["port_range_max"] = portRange(r.Ports)
				}
				if _, err := o.call(ctx, region, "network", "POST", "/security-group-rules", map[string]any{"security_group_rule": x}, nil); err != nil {
					return res.Group.resource(region), half(err, "The firewall was created without all its rules")
				}
				n++
			}
		}
		out := res.Group.resource(region)
		out.Detail = count(n, "rule")
		return out, nil
	case "network":
		p, err := netip.ParsePrefix(in.Range)
		if err != nil {
			return Resource{}, definite("Not a network range")
		}
		var res struct {
			Network ovhNet `json:"network"`
		}
		if _, err := o.call(ctx, region, "network", "POST", "/networks", map[string]any{"network": map[string]any{"name": in.Name}}, &res); err != nil {
			return Resource{}, err
		}
		if !ovhPartPattern.MatchString(res.Network.ID) {
			return Resource{}, errUncertain
		}
		out := Resource{Kind: "network", ID: region + "/" + res.Network.ID, Name: in.Name, Location: region, Detail: p.String(), Tags: map[string]string{}}
		_, err = o.call(ctx, region, "network", "POST", "/subnets", map[string]any{"subnet": map[string]any{"network_id": res.Network.ID, "name": in.Name,
			"cidr": p.String(), "ip_version": 4, "enable_dhcp": true, "gateway_ip": nil}}, nil)
		return out, half(err, "The network was created without its subnet")
	case "volume":
		var res struct {
			Volume ovhVolume `json:"volume"`
		}
		if _, err := o.call(ctx, region, "volumev3", "POST", "/volumes", map[string]any{"volume": map[string]any{"name": in.Name, "size": in.SizeGB, "metadata": in.Tags}}, &res); err != nil {
			return Resource{}, err
		}
		if !ovhPartPattern.MatchString(res.Volume.ID) {
			return Resource{}, errUncertain
		}
		out := res.Volume.resource(region)
		if in.Server == "" {
			return out, nil
		}
		r, server, err := o.split(in.Server)
		if err != nil || r != region {
			return out, definite("The volume was created but not attached: the server is not in %s", region)
		}
		attach := func() error {
			if err := until(ctx, func(ctx context.Context) (bool, error) {
				var now struct {
					Volume ovhVolume `json:"volume"`
				}
				_, err := o.call(ctx, region, "volumev3", "GET", "/volumes/"+res.Volume.ID, nil, &now)
				return now.Volume.Status == "available", err
			}); err != nil {
				return err
			}
			_, err := o.call(ctx, region, "compute", "POST", "/servers/"+server+"/os-volume_attachments", map[string]any{"volumeAttachment": map[string]string{"volumeId": res.Volume.ID}}, nil)
			return err
		}
		if err := attach(); err != nil {
			return out, half(err, "The volume was created but not attached")
		}
		out.Attached, out.InUse = in.Server, true
		return out, nil
	}
	return Resource{}, unknownAction("OVHcloud")
}

func (o *ovh) DeleteResource(ctx context.Context, kind, id string) error {
	region, item, err := o.split(id)
	if err != nil {
		return err
	}
	at, ok := map[string][2]string{"snapshot": {"image", "/images/"}, "volume": {"volumev3", "/volumes/"}, "ip": {"network", "/floatingips/"},
		"firewall": {"network", "/security-groups/"}, "network": {"network", "/networks/"}, "ssh-key": {"compute", "/os-keypairs/"}}[kind]
	if !ok {
		return unknownAction("OVHcloud")
	}
	status, err := o.call(ctx, region, at[0], "DELETE", at[1]+item, nil, nil)
	if status == 404 && !noService(err) {
		return nil
	}
	return err
}
