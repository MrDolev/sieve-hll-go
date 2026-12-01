// Package netfilter excludes client IPs that fall inside configured CIDR ranges and normalizes CIDR configuration values.
package netfilter

import (
	"fmt"
	"net/netip"
	"strings"
)

// NetFilterI reports whether a client IP must be excluded from collection.
type NetFilterI interface {
	Filter(ip string) bool
}

// NetFilter implements NetFilterI with a list of CIDR ranges in canonical string form.
type NetFilter struct {
	cidr []string
}

// NewNetFilter builds a filter from CIDR ranges already validated and normalized by NormalizeCIDR.
func NewNetFilter(cidr []string) *NetFilter {
	return &NetFilter{
		cidr: cidr,
	}
}

// Filter reports whether ip is inside any configured CIDR range and must be excluded; invalid addresses return false.
func (nt *NetFilter) Filter(ip string) bool {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, mask := range nt.cidr {
		prefix, err := netip.ParsePrefix(mask)
		if err != nil {
			continue
		}
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// NormalizeCIDR validates every entry of cidr and returns them in canonical
// form. A bare address is turned into a single-host prefix (/32 or /128).
// Empty entries are skipped.
func NormalizeCIDR(cidr []string) ([]string, error) {
	results := make([]string, 0, len(cidr))
	for _, entry := range cidr {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if addr, err := netip.ParseAddr(entry); err == nil {
			addr = addr.Unmap()
			results = append(results, netip.PrefixFrom(addr, addr.BitLen()).String())
			continue
		}
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			return nil, fmt.Errorf("invalid CIDR %q: %w", entry, err)
		}
		if prefix.Addr().Is4In6() && prefix.Bits() >= 96 { // Filter unmaps addresses, so mapped prefixes must be unmapped too
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
		}
		results = append(results, prefix.Masked().String())
	}
	return results, nil
}
