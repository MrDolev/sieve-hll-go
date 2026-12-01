// Package clientip resolves the real client IP of a request, honoring forwarded headers only when the TCP peer is a trusted proxy.
package clientip

import (
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
)

// ErrNoClientIP is returned when the request RemoteAddr cannot be parsed into a valid IP address.
var ErrNoClientIP = errors.New("clientip: cannot resolve client address")

// ErrMalformedForwardedFor is returned when a trusted proxy sends an X-Forwarded-For entry that is not a valid IP.
var ErrMalformedForwardedFor = errors.New("clientip: malformed X-Forwarded-For from trusted proxy")

// ErrCatchAllProxy is returned when a trusted prefix covers every address (0.0.0.0/0, ::/0), which would restore unconditional header trust.
var ErrCatchAllProxy = errors.New("clientip: catch-all trusted proxy")

const (
	headerForwardedFor = "X-Forwarded-For"
	headerRealIP       = "X-Real-IP"
)

// ResolverI returns the client address for a request; the handler depends on it so tests can inject a mock.
type ResolverI interface {
	ClientIP(r *http.Request) (netip.Addr, error)
}

// Resolver implements ResolverI using a fixed list of trusted proxy prefixes parsed once at startup.
type Resolver struct {
	trusted []netip.Prefix
}

// Compile-time check: build fails if Resolver stops implementing ResolverI.
var _ ResolverI = (*Resolver)(nil)

// NewResolver parses the trusted proxy prefixes once, rejecting invalid entries and catch-all prefixes such as 0.0.0.0/0.
func NewResolver(trusted []string) (*Resolver, error) {
	prefixes := make([]netip.Prefix, 0, len(trusted))
	for _, entry := range trusted {
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			return nil, err
		}
		prefix = unmapPrefix(prefix) // before the check: ::ffff:0.0.0.0/96 is 0.0.0.0/0 too
		if prefix.Bits() == 0 {
			return nil, fmt.Errorf("%w: %q would trust every client, list the proxy addresses instead", ErrCatchAllProxy, entry)
		}
		prefixes = append(prefixes, prefix)
	}
	return &Resolver{trusted: prefixes}, nil
}

// unmapPrefix turns an IPv4-mapped prefix (::ffff:10.0.0.0/104) into its IPv4 form, since peers and hops are always unmapped.
func unmapPrefix(prefix netip.Prefix) netip.Prefix {
	if prefix.Addr().Is4In6() && prefix.Bits() >= 96 {
		return netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96).Masked()
	}
	return prefix
}

// NewDefaultResolver returns a resolver that trusts no proxy, so every request resolves to its RemoteAddr.
func NewDefaultResolver() *Resolver {
	return &Resolver{}
}

// ClientIP returns the client address, honoring forwarded headers only when the TCP peer is a trusted proxy.
func (rs *Resolver) ClientIP(r *http.Request) (netip.Addr, error) {
	peer, err := remoteAddr(r)
	if err != nil {
		return netip.Addr{}, err
	}
	if !rs.isTrusted(peer) {
		return peer, nil
	}

	// When XFF is present it alone decides: a proxy that appends XFF may pass a client-sent X-Real-IP through untouched.
	if lines := r.Header.Values(headerForwardedFor); len(lines) > 0 {
		// Join every line: Get returns only the first one, which the client controls.
		ip, ok, err := rs.fromForwardedFor(strings.Join(lines, ","))
		if err != nil {
			return netip.Addr{}, err
		}
		if ok {
			return ip, nil
		}
		return peer, nil
	}

	if ip, ok := fromRealIP(r.Header.Get(headerRealIP)); ok {
		return ip, nil
	}

	return peer, nil
}

func (rs *Resolver) isTrusted(addr netip.Addr) bool {
	if rs == nil { // typed-nil *Resolver behaves like the default: trust nobody
		return false
	}
	for _, prefix := range rs.trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func remoteAddr(r *http.Request) (netip.Addr, error) {
	addrPort, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("%w: %v", ErrNoClientIP, err)
	}
	return addrPort.Addr().Unmap(), nil
}

// fromForwardedFor walks X-Forwarded-For right to left, returning the first untrusted hop; an invalid entry reached on the walk is an error.
func (rs *Resolver) fromForwardedFor(forwardedFor string) (netip.Addr, bool, error) {
	if strings.TrimSpace(forwardedFor) == "" {
		return netip.Addr{}, false, nil
	}
	hops := strings.Split(forwardedFor, ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop := strings.TrimSpace(hops[i])
		addr, err := netip.ParseAddr(hop)
		if err != nil {
			return netip.Addr{}, false, fmt.Errorf("%w: %q", ErrMalformedForwardedFor, hop)
		}
		addr = addr.Unmap()
		if !rs.isTrusted(addr) {
			return addr, true, nil
		}
	}
	return netip.Addr{}, false, nil
}

func fromRealIP(fromRealIP string) (netip.Addr, bool) {
	realIP := strings.TrimSpace(fromRealIP)
	ip, err := netip.ParseAddr(realIP)
	if err != nil {
		return netip.Addr{}, false
	}
	return ip.Unmap(), true
}
