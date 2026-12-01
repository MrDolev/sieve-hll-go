package clientip

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"testing"
)

// TestNewResolver checks prefix parsing, error reporting and that IPv4-mapped prefixes are unmapped so they match unmapped peers.
func TestNewResolver(t *testing.T) {
	tests := []struct {
		name    string
		trusted []string
		want    []netip.Prefix
		wantErr bool
		errIs   error // when set, the error must wrap it
	}{
		{
			name:    "valid ipv4 and ipv6 prefixes",
			trusted: []string{"10.0.0.0/8", "::1/128"},
			want:    []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("::1/128")},
		},
		{
			name:    "empty list trusts nobody",
			trusted: nil,
			want:    []netip.Prefix{},
		},
		{
			name:    "ipv4-mapped prefix is unmapped",
			trusted: []string{"::ffff:10.0.0.0/104"},
			want:    []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
		},
		{
			name:    "invalid prefix",
			trusted: []string{"10.0.0.0/8", "proxy.local"},
			wantErr: true,
		},
		{
			name:    "bare address is not a prefix",
			trusted: []string{"10.0.0.1"},
			wantErr: true,
		},
		{
			name:    "ipv4 catch-all is rejected",
			trusted: []string{"10.0.0.0/8", "0.0.0.0/0"},
			wantErr: true,
			errIs:   ErrCatchAllProxy,
		},
		{
			name:    "ipv6 catch-all is rejected",
			trusted: []string{"::/0"},
			wantErr: true,
			errIs:   ErrCatchAllProxy,
		},
		{
			name:    "ipv4-mapped catch-all is rejected",
			trusted: []string{"::ffff:0.0.0.0/96"},
			wantErr: true,
			errIs:   ErrCatchAllProxy,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := NewResolver(tt.trusted)
			if (err != nil) != tt.wantErr {
				t.Fatalf("NewResolver(%v) error = %v, wantErr %v", tt.trusted, err, tt.wantErr)
			}
			if tt.errIs != nil && !errors.Is(err, tt.errIs) {
				t.Fatalf("NewResolver(%v) error = %v, want %v", tt.trusted, err, tt.errIs)
			}
			if tt.wantErr {
				return
			}
			if !reflect.DeepEqual(got.trusted, tt.want) {
				t.Errorf("NewResolver(%v).trusted = %v, want %v", tt.trusted, got.trusted, tt.want)
			}
		})
	}
}

// TestClientIPMappedTrustedProxy checks that a proxy configured in IPv4-mapped form is trusted when it connects over IPv6.
func TestClientIPMappedTrustedProxy(t *testing.T) {
	resolver, err := NewResolver([]string{"::ffff:10.0.0.0/104"})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "[::ffff:10.0.0.2]:1234"
	req.Header.Set("X-Forwarded-For", "198.51.100.9")

	got, err := resolver.ClientIP(req)
	if err != nil {
		t.Fatalf("ClientIP() error = %v", err)
	}
	if got.String() != "198.51.100.9" {
		t.Errorf("ClientIP() = %s, want 198.51.100.9", got)
	}
}

func TestClientIP(t *testing.T) {
	resolver, err := NewResolver([]string{"10.0.0.0/8", "::1/128"})
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name       string
		remoteAddr string
		headers    map[string][]string // each value is one header line, in arrival order
		want       string
		wantErr    error
	}{
		{
			name:       "R1 untrusted peer ignores XFF",
			remoteAddr: "203.0.113.7:1234",
			headers:    map[string][]string{"X-Forwarded-For": {"1.2.3.4"}},
			want:       "203.0.113.7",
		},
		{
			name:       "R2 untrusted peer ignores X-Real-IP",
			remoteAddr: "203.0.113.7:1234",
			headers:    map[string][]string{"X-Real-IP": {"1.2.3.4"}},
			want:       "203.0.113.7",
		},
		{
			name:       "R4 client-prepended entry is skipped",
			remoteAddr: "10.0.0.5:1234",
			headers:    map[string][]string{"X-Forwarded-For": {"1.2.3.4, 198.51.100.9"}},
			want:       "198.51.100.9",
		},
		{
			name:       "R5 chained trusted proxies are skipped",
			remoteAddr: "10.0.0.5:1234",
			headers:    map[string][]string{"X-Forwarded-For": {"198.51.100.9, 10.0.0.6"}},
			want:       "198.51.100.9",
		},
		{
			name:       "R6 all-trusted XFF falls back to peer",
			remoteAddr: "10.0.0.5:1234",
			headers:    map[string][]string{"X-Forwarded-For": {"10.0.0.6, 10.0.0.7"}},
			want:       "10.0.0.5",
		},
		{
			name:       "R10 ipv6 trusted peer and client",
			remoteAddr: "[::1]:1234",
			headers:    map[string][]string{"X-Forwarded-For": {"2001:db8::1"}},
			want:       "2001:db8::1",
		},
		{
			name:       "R11 ipv4-mapped trusted peer is unmapped",
			remoteAddr: "[::ffff:10.0.0.5]:1234",
			headers:    map[string][]string{"X-Forwarded-For": {"198.51.100.9"}},
			want:       "198.51.100.9",
		},
		{
			name:       "R3 trusted proxy uses XFF",
			remoteAddr: "10.0.0.5:1234",
			headers:    map[string][]string{"X-Forwarded-For": {"198.51.100.9"}},
			want:       "198.51.100.9",
		},
		{
			name:       "client XFF line plus proxy XFF line uses the proxy one",
			remoteAddr: "10.0.0.5:1234",
			headers:    map[string][]string{"X-Forwarded-For": {"6.6.6.6", "198.51.100.9"}},
			want:       "198.51.100.9",
		},
		{
			name:       "malformed XFF from trusted proxy is rejected",
			remoteAddr: "10.0.0.5:1234",
			headers:    map[string][]string{"X-Forwarded-For": {"not-an-ip"}},
			wantErr:    ErrMalformedForwardedFor,
		},
		{
			name:       "malformed XFF does not fall back to X-Real-IP",
			remoteAddr: "10.0.0.5:1234",
			headers: map[string][]string{
				"X-Forwarded-For": {"198.51.100.9, 999.1.1.1"},
				"X-Real-IP":       {"198.51.100.9"},
			},
			wantErr: ErrMalformedForwardedFor,
		},
		{
			name:       "R8 X-Real-IP used only when XFF is absent",
			remoteAddr: "10.0.0.5:1234",
			headers:    map[string][]string{"X-Real-IP": {"198.51.100.9"}},
			want:       "198.51.100.9",
		},
		{
			name:       "all-trusted XFF ignores client-chosen X-Real-IP",
			remoteAddr: "10.0.0.5:1234",
			headers: map[string][]string{
				"X-Forwarded-For": {"10.1.2.3"},
				"X-Real-IP":       {"6.6.6.6"},
			},
			want: "10.0.0.5",
		},
		{
			name:       "R12 unparsable RemoteAddr",
			remoteAddr: "garbage",
			wantErr:    ErrNoClientIP,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			testReq := httptest.NewRequest(http.MethodGet, "/", nil)
			testReq.RemoteAddr = tt.remoteAddr

			for key, lines := range tt.headers {
				for _, line := range lines {
					testReq.Header.Add(key, line)
				}
			}

			got, err := resolver.ClientIP(testReq)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("ClientIP() error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ClientIP() unexpected error = %v", err)
			}
			if got.String() != tt.want {
				t.Errorf("ClientIP() = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestIsTrusted(t *testing.T) {
	resolver, err := NewResolver([]string{"10.0.0.0/8", "::1/128"})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		trusted netip.Addr
		want    bool
	}{
		{"ipv4 in prefix", netip.MustParseAddr("10.0.0.5"), true},
		{"ipv4 outside prefix", netip.MustParseAddr("203.0.113.7"), false},
		{"ipv6 loopback", netip.MustParseAddr("::1"), true},
		{"ipv6 outside", netip.MustParseAddr("2001:db8::1"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := resolver.isTrusted(tt.trusted); got != tt.want {
				t.Errorf("isTrusted() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRemoteAddr(t *testing.T) {
	tests := []struct {
		name       string
		remoteAddr string
		want       string
		wantErr    bool
	}{
		{name: "ipv4 peer", remoteAddr: "203.0.113.7:1234", want: "203.0.113.7"},
		{name: "ipv6 peer", remoteAddr: "[2001:db8::1]:1234", want: "2001:db8::1"},
		{name: "ipv4-mapped peer is unmapped", remoteAddr: "[::ffff:10.0.0.5]:1234", want: "10.0.0.5"},
		{name: "unparsable peer", remoteAddr: "garbage", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			testReq := httptest.NewRequest(http.MethodGet, "/", nil)
			testReq.RemoteAddr = tt.remoteAddr

			got, err := remoteAddr(testReq)
			if tt.wantErr {
				if !errors.Is(err, ErrNoClientIP) {
					t.Fatalf("remoteAddr() error = %v, want ErrNoClientIP", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("remoteAddr() error = %v", err)
			}
			if got.String() != tt.want {
				t.Errorf("remoteAddr() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFromForwardedFor(t *testing.T) {
	resolver, err := NewResolver([]string{"10.0.0.0/8", "::1/128"})
	if err != nil {
		t.Fatalf("error %v", err)
	}
	tests := []struct {
		name     string
		value    string
		wantAddr netip.Addr
		wantOK   bool
		wantErr  bool
	}{
		{"single client", "198.51.100.9", netip.MustParseAddr("198.51.100.9"), true, false},
		{"client prepended spoof", "1.2.3.4, 198.51.100.9", netip.MustParseAddr("198.51.100.9"), true, false},
		{"chained trusted proxy", "198.51.100.9,10.0.0.6", netip.MustParseAddr("198.51.100.9"), true, false},
		{"garbage left of client is never parsed", "garbage, 198.51.100.9", netip.MustParseAddr("198.51.100.9"), true, false},
		{"all trusted", "10.0.0.6", netip.Addr{}, false, false},
		{"absent header", "", netip.Addr{}, false, false},
		{"garbage", "not-an-ip", netip.Addr{}, false, true},
		{"garbage right of client stops the walk", "198.51.100.9, garbage", netip.Addr{}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			addr, ok, err := resolver.fromForwardedFor(tt.value)
			if (err != nil) != tt.wantErr {
				t.Fatalf("fromForwardedFor(%q) error = %v, wantErr %v", tt.value, err, tt.wantErr)
			}
			if tt.wantErr && !errors.Is(err, ErrMalformedForwardedFor) {
				t.Fatalf("fromForwardedFor(%q) error = %v, want ErrMalformedForwardedFor", tt.value, err)
			}
			if addr != tt.wantAddr {
				t.Errorf("fromForwardedFor(%q) addr = %v, want %v", tt.value, addr, tt.wantAddr)
			}
			if ok != tt.wantOK {
				t.Errorf("fromForwardedFor(%q) ok = %v, want %v", tt.value, ok, tt.wantOK)
			}
		})
	}
}

// TestFromRealIP checks that X-Real-IP accepts exactly one valid address and rejects empty, garbage or list values.
func TestFromRealIP(t *testing.T) {
	tests := []struct {
		name     string
		value    string
		wantAddr netip.Addr
		boolean  bool
	}{
		{"ipv4", "198.51.100.9", netip.MustParseAddr("198.51.100.9"), true},
		{"surrounding spaces", " 198.51.100.9 ", netip.MustParseAddr("198.51.100.9"), true},
		{"ipv6", "2001:db8::1", netip.MustParseAddr("2001:db8::1"), true},
		{"ipv4-mapped is unmapped", "::ffff:198.51.100.9", netip.MustParseAddr("198.51.100.9"), true},
		{"empty", "", netip.Addr{}, false},
		{"garbage", "not-an-ip", netip.Addr{}, false},
		{"list not accepted", "1.2.3.4, 5.6.7.8", netip.Addr{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			addr, got := fromRealIP(tt.value)
			if addr != tt.wantAddr {
				t.Errorf("fromRealIP(%q) addr = %v, want %v", tt.value, addr, tt.wantAddr)
			}
			if got != tt.boolean {
				t.Errorf("fromRealIP(%q) ok = %v, want %v", tt.value, got, tt.boolean)
			}
		})
	}
}

// TestDefaultResolver checks that the default and typed-nil resolvers trust no proxy and always return RemoteAddr.
func TestDefaultResolver(t *testing.T) {
	var typedNil *Resolver
	for name, resolver := range map[string]*Resolver{"default": NewDefaultResolver(), "typed nil": typedNil} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = "10.0.0.5:1234"
			req.Header.Set("X-Forwarded-For", "1.2.3.4")
			req.Header.Set("X-Real-IP", "5.6.7.8")

			got, err := resolver.ClientIP(req)
			if err != nil {
				t.Fatalf("ClientIP() error = %v", err)
			}
			if got.String() != "10.0.0.5" {
				t.Errorf("ClientIP() = %s, want 10.0.0.5", got)
			}
		})
	}
}
