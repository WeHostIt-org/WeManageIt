package incidents

import (
	"context"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"wemanageit/internal/modules/alerts"
)

// guardTargets applies the SSRF guard to an Apprise contact method's
// Apprise URLs. The Apprise API connects to their hosts itself, beyond the
// guarded client, so a host that is, or resolves to, a private or metadata
// address is refused unless an administrator allowed it. Many schemes put
// a token where the host goes (tgram://<bot token>/<chat>,
// discord://<webhook id>/<token>); a host part that does not resolve is
// one of those and passes. The check is made when the method is saved.
func (m *Module) guardTargets(ctx context.Context, targets string) error {
	for _, t := range alerts.AppriseTargets(targets) {
		host := targetHost(t)
		if host == "" {
			continue
		}
		if ip, ok := numericHost(host); ok {
			host = ip.String()
		} else if _, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host); err != nil {
			continue
		}
		if err := m.guardHost(ctx, host); err != nil {
			return err
		}
	}
	return nil
}

// targetHost is the host part of an Apprise URL: after the scheme and any
// user information, without a numeric port. Go's URL parser refuses many
// Apprise URLs (a bot token reads as a host with a bad port), so this
// takes the authority apart the way Apprise does.
func targetHost(t string) string {
	_, rest, ok := strings.Cut(t, "://")
	if !ok {
		return ""
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	if i := strings.LastIndexByte(rest, '@'); i >= 0 {
		rest = rest[i+1:]
	}
	if strings.HasPrefix(rest, "[") {
		if i := strings.IndexByte(rest, ']'); i > 0 {
			return rest[1:i]
		}
		return ""
	}
	if i := strings.LastIndexByte(rest, ':'); i >= 0 {
		if _, err := strconv.Atoi(rest[i+1:]); err == nil {
			rest = rest[:i]
		}
	}
	return rest
}

// numericHost reads a host the way inet_aton does, so 2130706433,
// 0x7f.1 and 0177.0.0.1 are seen as the addresses Apprise's resolver
// would make of them.
func numericHost(host string) (netip.Addr, bool) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip, true
	}
	parts := strings.Split(host, ".")
	if len(parts) > 4 {
		return netip.Addr{}, false
	}
	nums := make([]uint64, len(parts))
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 0, 32)
		if err != nil || p == "" {
			return netip.Addr{}, false
		}
		nums[i] = n
	}
	// The last part fills the bytes the others leave.
	var v uint64
	for i, n := range nums[:len(nums)-1] {
		if n > 255 {
			return netip.Addr{}, false
		}
		v |= n << (8 * (3 - i))
	}
	last := nums[len(nums)-1]
	if last >= 1<<(8*(5-len(nums))) {
		return netip.Addr{}, false
	}
	v |= last
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}), true
}
