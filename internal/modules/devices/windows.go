package devices

import (
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
)

// Windows on a device: what Core adds to what the agent reports
// (docs/WINDOWS.md).

// Support is until when Microsoft gives a system security updates.
type Support struct {
	// Ends is a date, or "" when Core does not know this version.
	Ends string `json:"ends"`
	// State is supported, ending (within 180 days), ended or unknown.
	State string `json:"state"`
	// Extended: the date holds because Extended Security Updates are on.
	Extended bool `json:"extended"`
}

// The dates of learn.microsoft.com/windows/release-health, read on
// 2027-01-02. Clients go by version, because editions end apart.
var (
	windowsClients = map[int]struct{ home, business, ltsc, iotLTSC string }{
		14393: {home: "2018-04-10", business: "2019-04-09", ltsc: "2026-10-13"},
		17763: {home: "2020-11-10", business: "2021-05-11", ltsc: "2029-01-09"},
		19044: {home: "2023-06-13", business: "2024-06-11", ltsc: "2027-01-12", iotLTSC: "2032-01-13"},
		19045: {home: "2025-10-14", business: "2025-10-14"},
		22000: {home: "2023-10-10", business: "2024-10-08"},
		22621: {home: "2024-10-08", business: "2025-10-14"},
		22631: {home: "2025-11-11", business: "2026-11-10"},
		26100: {home: "2026-10-13", business: "2027-10-12", ltsc: "2029-10-09", iotLTSC: "2034-10-10"},
		26200: {home: "2027-10-12", business: "2028-10-10"},
		26300: {home: "2028-10-10", business: "2029-10-09"},
		28000: {home: "2028-03-14", business: "2029-03-13"},
	}
	windowsServers = map[int]string{
		14393: "2027-01-12", 17763: "2029-01-09", 20348: "2031-10-14", 25398: "2025-10-24", 26100: "2034-11-14",
	}
)

// Extended Security Updates of Windows 10 22H2: for people, and bought by
// organisations.
const esuHome, esuBusiness = "2027-10-12", "2028-10-10"

// supportOf says until when a Windows computer gets security updates.
func supportOf(w *agentprotocol.DeviceWindows, now time.Time) Support {
	s := Support{State: "unknown"}
	edition := strings.ToLower(w.Edition)
	if w.Server {
		s.Ends = windowsServers[w.Build]
	} else if c, ok := windowsClients[w.Build]; ok {
		business := strings.HasPrefix(edition, "enterprise") || strings.HasPrefix(edition, "education") || strings.HasPrefix(edition, "iotenterprise") || strings.HasPrefix(edition, "serverrdsh")
		switch {
		case strings.HasPrefix(edition, "iotenterprises") && c.iotLTSC != "":
			s.Ends = c.iotLTSC
		case strings.HasPrefix(edition, "iotenterprises") || strings.HasPrefix(edition, "enterprises"):
			s.Ends = c.ltsc
		case business:
			s.Ends = c.business
		default:
			s.Ends = c.home
		}
		if w.Build == 19045 && w.ExtendedUpdates {
			s.Extended, s.Ends = true, esuHome
			if business {
				s.Ends = esuBusiness
			}
		}
	} else if w.Build > 0 && w.Build < 19044 {
		// Every older version of a client has ended.
		s.State = "ended"
	}
	if end, err := time.Parse(time.DateOnly, s.Ends); err == nil {
		// Updates come on the last day itself.
		switch left := end.AddDate(0, 0, 1).Sub(now); {
		case left <= 0:
			s.State = "ended"
		case left < 180*24*time.Hour:
			s.State = "ending"
		default:
			s.State = "supported"
		}
	}
	return s
}

// protection is whether an antivirus guards the computer: on, off or
// unknown, and what it is. Old definitions count as off.
func protection(w *agentprotocol.DeviceWindows, now time.Time) (state, have string) {
	for _, a := range w.Antivirus {
		if a.Enabled && !strings.Contains(strings.ToLower(a.Name), "defender") {
			if !a.Current {
				return agentprotocol.SecurityOff, a.Name + " with old definitions"
			}
			return agentprotocol.SecurityOn, a.Name
		}
	}
	d := w.Defender
	if d == nil {
		return agentprotocol.SecurityUnknown, ""
	}
	if !d.Enabled || !d.RealTime {
		return agentprotocol.SecurityOff, "Off"
	}
	if at, err := time.Parse(time.RFC3339, d.DefinitionsAt); err == nil && now.Sub(at) > 7*24*time.Hour {
		return agentprotocol.SecurityOff, "Definitions from " + at.Format("January 2")
	}
	return agentprotocol.SecurityOn, "Microsoft Defender"
}

// firewallOff names the kinds of network without a firewall; known is
// whether the computer said.
func firewallOff(w *agentprotocol.DeviceWindows) (off []string, known bool) {
	for _, zone := range []string{"domain", "private", "public"} {
		if z, ok := w.Firewall[zone]; ok {
			known = true
			if !z.Enabled {
				off = append(off, zone)
			}
		}
	}
	return off, known
}

func tidyWindows(w *agentprotocol.DeviceWindows) {
	const max = agentprotocol.MaxDeviceText
	for _, p := range []*string{&w.Edition, &w.Release, &w.Domain} {
		*p = clean(*p, max)
	}
	w.Volumes, _ = cut(w.Volumes, 50)
	for i := range w.Volumes {
		v := &w.Volumes[i]
		v.Drive, v.Label, v.FileSystem = clean(v.Drive, 40), clean(v.Label, 60), clean(v.FileSystem, 20)
	}
	w.BitLocker, _ = cut(w.BitLocker, 50)
	for i := range w.BitLocker {
		b := &w.BitLocker[i]
		b.Drive, b.State = clean(b.Drive, 40), oneOf(b.State, "unknown", "on", "off")
	}
	if w.TPM != nil {
		w.TPM.Version = clean(w.TPM.Version, 20)
	}
	if d := w.Defender; d != nil {
		d.Mode, d.Definitions, d.DefinitionsAt, d.LastScanAt = clean(d.Mode, 60), clean(d.Definitions, 40), when(d.DefinitionsAt), when(d.LastScanAt)
	}
	w.Antivirus, _ = cut(w.Antivirus, 10)
	for i := range w.Antivirus {
		w.Antivirus[i].Name = clean(w.Antivirus[i].Name, 120)
	}
	zones := map[string]agentprotocol.WindowsFWZone{}
	for _, k := range []string{"domain", "private", "public"} {
		if z, ok := w.Firewall[k]; ok {
			z.Inbound = clean(z.Inbound, 40)
			zones[k] = z
		}
	}
	w.Firewall = zones
	w.Administrators, _ = cut(w.Administrators, 100)
	for i := range w.Administrators {
		w.Administrators[i] = clean(w.Administrators[i], 200)
	}
	if w.Updates != nil {
		tidyPolicy(w.Updates)
	}
	w.Roles, _ = cut(w.Roles, 200)
	for i := range w.Roles {
		w.Roles[i] = clean(w.Roles[i], 120)
	}
}

// when keeps a time a device reported only if it is one.
func when(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
