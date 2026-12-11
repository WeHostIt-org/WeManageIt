package firewall

import "net/netip"

// GeoLookup is an address's country code, AS number and AS organisation from
// the GeoIP databases, empty while GeoIP is off or not downloaded yet.
// Security analytics (internal/modules/secanalytics) uses it for addresses
// in the audit trail, so it shares the one GeoIP store and its licence.
func (m *Module) GeoLookup(addr string) (string, int64, string) {
	g := m.geoLookup()
	if g == nil {
		return "", 0, ""
	}
	a, err := netip.ParseAddr(addr)
	if err != nil {
		return "", 0, ""
	}
	return g.lookup(a)
}
