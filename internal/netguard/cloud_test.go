package netguard

import (
	"errors"
	"net/netip"
	"testing"
)

// TestCheckCloud: a cloud's service is never at an address that a cloud
// gives its machines, whatever is allowed.
func TestCheckCloud(t *testing.T) {
	for a, want := range map[string]error{
		"169.254.169.254": ErrMetadata, "::ffff:169.254.169.254": ErrMetadata, "64:ff9b::a9fe:a9fe": ErrMetadata, "192.0.0.192": ErrMetadata,
		"fd00:ec2::254": ErrMetadata, "fd00:ec2::23": ErrMetadata, "fd00:ec2:1::1": ErrMetadata, "fd00:ec2::254%eth0": ErrMetadata, "100.100.100.200": ErrMetadata,
		"169.254.170.2": ErrLinkLocal, "::ffff:169.254.170.2": ErrLinkLocal, "2002:a9fe:aa02::": ErrLinkLocal, "fe80::1": ErrLinkLocal, "fe80::1%eth0": ErrLinkLocal,
		"10.0.0.5": nil, "fd00:ec3::1": nil, "127.0.0.1": nil, "192.0.2.1": nil, "2001:db8::1": nil,
	} {
		if err := CheckCloud(netip.MustParseAddr(a), true); !errors.Is(err, want) || want == nil && err != nil {
			t.Errorf("%s: %v", a, err)
		}
	}
	for a, want := range map[string]error{"10.0.0.5": ErrPrivate, "fd00:ec3::1": ErrPrivate, "127.0.0.1": ErrPrivate, "fe80::1": ErrLinkLocal, "192.0.2.1": nil} {
		if err := CheckCloud(netip.MustParseAddr(a), false); !errors.Is(err, want) || want == nil && err != nil {
			t.Errorf("%s, private ones refused: %v", a, err)
		}
	}
}
