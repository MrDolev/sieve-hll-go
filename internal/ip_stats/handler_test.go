package ip_stats_test

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	clientIP "github.com/mrdolev/sieve-hll-go/internal/client_ip"
	ipstats "github.com/mrdolev/sieve-hll-go/internal/ip_stats"
	"github.com/mrdolev/sieve-hll-go/mocks"
	"go.uber.org/mock/gomock"
)

const handlerIP string = "192.168.0.1"

// TestIPStatsHandlerCollect checks how each resolver result maps to filtering, collection and the HTTP status code.
func TestIPStatsHandlerCollect(t *testing.T) {
	tests := []struct {
		name        string
		resolvedIP  netip.Addr // what the mock ClientIP returns
		resolverErr error      // non-nil: resolver failed
		filter      bool
		statusCode  int
	}{
		{
			name:       "collects resolved ipv4",
			resolvedIP: netip.MustParseAddr(handlerIP),
			statusCode: http.StatusOK,
		},
		{
			name:       "collects resolved ipv6",
			resolvedIP: netip.MustParseAddr("2001:db8::1"),
			statusCode: http.StatusOK,
		},
		{
			name:       "skips filtered ip",
			resolvedIP: netip.MustParseAddr(handlerIP),
			filter:     true,
			statusCode: http.StatusNoContent,
		},
		{
			name:        "rejects unresolvable ip",
			resolverErr: clientIP.ErrNoClientIP,
			statusCode:  http.StatusBadRequest,
		},
		{
			name:        "rejects malformed forwarded-for",
			resolverErr: clientIP.ErrMalformedForwardedFor,
			statusCode:  http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			controller := gomock.NewController(t)

			ipStatsService := mocks.NewMockIPStatsServiceI(controller)
			resolver := mocks.NewMockResolverI(controller)
			netFilter := mocks.NewMockNetFilterI(controller)

			request := httptest.NewRequest(http.MethodGet, "http://example.com", nil)
			resolver.EXPECT().ClientIP(request).Return(tt.resolvedIP, tt.resolverErr).Times(1)

			if tt.resolverErr == nil {
				ip := tt.resolvedIP.String()
				ipStatsService.EXPECT().GetFilter().Return(netFilter).Times(1)
				netFilter.EXPECT().Filter(ip).Return(tt.filter).Times(1)
				if !tt.filter {
					ipStatsService.EXPECT().Collect(request.Context(), ip).Times(1)
				}
			}

			handler := ipstats.NewHandler(ipStatsService, resolver)
			responseWriter := httptest.NewRecorder()

			handler.Collect(responseWriter, request)

			if responseWriter.Code != tt.statusCode {
				t.Fatalf("unexpected status code: got %d want %d", responseWriter.Code, tt.statusCode)
			}
		})
	}
}

// TestIPStatsHandlerCollectWithoutResolver checks that a missing resolver falls back to RemoteAddr and ignores spoofed forwarded headers.
func TestIPStatsHandlerCollectWithoutResolver(t *testing.T) {
	var typedNil *clientIP.Resolver
	tests := []struct {
		name     string
		resolver clientIP.ResolverI
	}{
		{name: "nil interface", resolver: nil},
		{name: "typed nil resolver", resolver: typedNil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			controller := gomock.NewController(t)

			ipStatsService := mocks.NewMockIPStatsServiceI(controller)
			netFilter := mocks.NewMockNetFilterI(controller)

			request := httptest.NewRequest(http.MethodGet, "http://example.com", nil)
			request.Header.Set("X-Forwarded-For", "1.2.3.4") // spoof attempt, must be ignored
			peer := "192.0.2.1"                              // httptest default RemoteAddr host

			ipStatsService.EXPECT().GetFilter().Return(netFilter).Times(1)
			netFilter.EXPECT().Filter(peer).Return(false).Times(1)
			ipStatsService.EXPECT().Collect(request.Context(), peer).Times(1)

			handler := ipstats.NewHandler(ipStatsService, tt.resolver)
			responseWriter := httptest.NewRecorder()

			handler.Collect(responseWriter, request)

			if responseWriter.Code != http.StatusOK {
				t.Fatalf("unexpected status code: got %d want %d", responseWriter.Code, http.StatusOK)
			}
		})
	}
}
