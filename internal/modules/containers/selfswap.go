package containers

import (
	"context"
	"encoding/json"
	"io"
	"reflect"
	"strings"

	"wemanageit/internal/platform"
)

// SwapImage replaces a container with a copy of itself running image, the
// way `docker compose up` recreates a service after a pull: everything the
// container was created with is kept, including its Compose labels, ports,
// mounts and networks, while settings the old image supplied (environment,
// entrypoint, labels and the like) follow the new image. The original is
// stopped and kept under the returned backup name; it is restored when the
// replacement cannot start. In-app upgrades use it to replace Core and agents.
func SwapImage(ctx context.Context, e *Engine, id, image string, out io.Writer) (backup string, err error) {
	old, err := inspectContainer(ctx, e, id)
	if err != nil {
		return "", err
	}
	defaults := map[string]any{}
	if b, err := e.Call(ctx, "GET", "/images/"+old.Image+"/json", nil); err == nil {
		var img struct{ Config map[string]any }
		if json.Unmarshal(b, &img) == nil && img.Config != nil {
			defaults = img.Config
		}
	}
	suffix := strings.ReplaceAll(platform.ID(), "-", "")[:12]
	in := containerExecution{Input: CreateInput{Name: strings.TrimPrefix(old.Name, "/"), Start: old.State.Running}, Original: old, Config: upgradeConfig(old, defaults, image), Suffix: suffix}
	if err = runContainer(ctx, e, in, out); err != nil {
		return "", err
	}
	return "wmi-backup-" + suffix, nil
}

// upgradeConfig is old's configuration with image, dropping what the old
// image supplied (defaults is its Config) so the new image's values apply.
func upgradeConfig(old *inspection, defaults map[string]any, image string) map[string]any {
	b, _ := json.Marshal(old.Config)
	var cfg map[string]any
	_ = json.Unmarshal(b, &cfg)
	b, _ = json.Marshal(old.HostConfig)
	var host map[string]any
	_ = json.Unmarshal(b, &host)
	if host == nil {
		host = map[string]any{}
	}
	cfg["HostConfig"] = host
	cfg["Image"] = image
	if hostname := stringValue(cfg["Hostname"]); hostname == old.ID || (len(old.ID) >= 12 && hostname == old.ID[:12]) {
		delete(cfg, "Hostname")
	}
	delete(cfg, "MacAddress")
	// Unchanged image defaults would otherwise pin the old image's values.
	for _, key := range []string{"Entrypoint", "Cmd", "WorkingDir", "User", "Healthcheck", "StopSignal", "Shell", "OnBuild"} {
		if defaults[key] != nil && reflect.DeepEqual(cfg[key], defaults[key]) {
			delete(cfg, key)
		}
	}
	inherited := map[string]bool{}
	for _, v := range stringsValue(defaults["Env"]) {
		inherited[v] = true
	}
	env := []string{}
	for _, v := range stringsValue(cfg["Env"]) {
		if !inherited[v] {
			env = append(env, v)
		}
	}
	cfg["Env"] = env
	imageLabels := object(defaults["Labels"])
	labels := map[string]any{}
	for k, v := range object(cfg["Labels"]) {
		if imageLabels[k] == nil || imageLabels[k] != v {
			labels[k] = v
		}
	}
	cfg["Labels"] = labels
	for _, key := range []string{"ExposedPorts", "Volumes"} {
		own := object(cfg[key])
		for k := range object(defaults[key]) {
			delete(own, k)
		}
		cfg[key] = own
	}
	// Anonymous volumes keep their data: name them in the new container.
	covered := map[string]bool{}
	for _, v := range stringsValue(host["Binds"]) {
		if parts := strings.Split(v, ":"); len(parts) > 1 {
			covered[parts[1]] = true
		}
	}
	mounts, _ := host["Mounts"].([]any)
	for _, v := range mounts {
		covered[stringValue(object(v)["Target"])] = true
	}
	for _, m := range old.Mounts {
		if m.Type == "volume" && m.Name != "" && !covered[m.Destination] {
			mounts = append(mounts, map[string]any{"Type": "volume", "Source": m.Name, "Target": m.Destination, "ReadOnly": !m.RW})
		}
	}
	if len(mounts) > 0 {
		host["Mounts"] = mounts
	}
	endpoints := map[string]any{}
	for name, network := range old.NetworkSettings.Networks {
		endpoint := map[string]any{}
		for _, key := range []string{"IPAMConfig", "Links", "DriverOpts"} {
			if network[key] != nil {
				endpoint[key] = network[key]
			}
		}
		aliases := []string{}
		for _, alias := range stringsValue(network["Aliases"]) {
			if alias != old.ID && (len(old.ID) < 12 || alias != old.ID[:12]) {
				aliases = append(aliases, alias)
			}
		}
		if len(aliases) > 0 {
			endpoint["Aliases"] = aliases
		}
		endpoints[name] = endpoint
	}
	cfg["NetworkingConfig"] = map[string]any{"EndpointsConfig": endpoints}
	return cfg
}
