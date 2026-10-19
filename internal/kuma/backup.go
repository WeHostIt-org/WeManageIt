package kuma

import (
	"encoding/json"
	"errors"
	"strings"
)

// ParseBackup reads a Kuma 1.x backup (Settings → Backup → Export, built
// in the browser by src/components/settings/Backup.vue): version,
// notificationList (as the notificationList event sends it: id, name,
// config as a JSON string, active, userId, isDefault) and monitorList
// (each monitor's toJSON with its secrets). Kuma's export has no proxies,
// but its import (uploadBackup) reads a proxyList, so one is read when
// present; WeManageIt's own export (GET /api/uptime/export) writes it.
// Tags come from the monitors.
func ParseBackup(data []byte) (Inventory, error) {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return Inventory{}, errors.New("The file is not JSON: export a backup from Uptime Kuma's Settings → Backup")
	}
	b := Object(raw)
	monitors, okM := b.Get("monitorList")
	notes, okN := b.Get("notificationList")
	if !okM && !okN {
		return Inventory{}, errors.New("The file has no monitorList or notificationList: it is not an Uptime Kuma backup")
	}
	inv := Inventory{Source: "backup", Address: "backup file", Version: b.Str("version"), Notes: []string{}}
	inv.Monitors = objects(monitors)
	if okN {
		for _, n := range objects(notes) {
			inv.Notifications = append(inv.Notifications, notification(n))
		}
	}
	if v, ok := b.Get("proxyList"); ok {
		inv.Proxies = objects(v)
	} else {
		for _, m := range inv.Monitors {
			if id := m.Str("proxyId", "proxy_id"); id != "" && id != "0" {
				inv.Notes = append(inv.Notes, "Kuma's backup does not include proxies: monitors that use one are imported without it. Connect to Kuma to import proxies.")
				break
			}
		}
	}
	if v, ok := b.Get("dockerHostList"); ok {
		inv.DockerHosts = objects(v)
	}
	var tags []Object
	if v, ok := b.Get("tagList", "tags"); ok {
		tags = objects(v)
	}
	inv.Tags = tagsFromMonitors(inv.Monitors, tags)
	inv.DockerHosts = dockerHostsFromMonitors(inv.Monitors, inv.DockerHosts)
	if len(inv.Monitors) == 0 && len(inv.Notifications) == 0 {
		inv.Notes = append(inv.Notes, "The backup holds no monitors or notifications.")
	}
	inv.Notes = append(inv.Notes, "A backup file has no maintenance windows, status pages or history; connect to Kuma to import those.")
	if strings.HasPrefix(inv.Version, "2.") {
		inv.Notes = append(inv.Notes, "Uptime Kuma 2.x no longer exports backups; this file may be incomplete.")
	}
	return inv, nil
}

// dockerHostsFromMonitors adds the Docker hosts monitors refer to that the
// source did not list (a 1.x backup names them only by ID).
func dockerHostsFromMonitors(monitors, known []Object) []Object {
	seen := map[string]bool{}
	for _, h := range known {
		seen[h.ID()] = true
	}
	out := append([]Object{}, known...)
	for _, m := range monitors {
		id := m.Str("docker_host", "dockerHost")
		if id == "" || id == "0" || seen[id] || m.Str("type") != "docker" {
			continue
		}
		seen[id] = true
		out = append(out, Object{"id": id, "name": "Docker host " + id, "docker_daemon": "", "docker_type": ""})
	}
	return out
}
