// Package ip_stats exposes the collect endpoint: it resolves the client IP, applies CIDR filtering and enqueues addresses for counting.
package ip_stats

import (
	"log"
	"net/http"

	clientIP "github.com/mrdolev/sieve-hll-go/internal/client_ip"
)

// IPStatsHandlerI is the HTTP handler contract the router registers for the collect path.
type IPStatsHandlerI interface {
	Collect(responseWriter http.ResponseWriter, request *http.Request)
}

// IPStatsHandler serves collect requests using an injected service and an optional client IP resolver.
type IPStatsHandler struct {
	service  IPStatsServiceI
	resolver clientIP.ResolverI
}

// NewHandler builds the collect handler; a nil resolver falls back to RemoteAddr-only resolution, ignoring forwarded headers.
func NewHandler(service IPStatsServiceI, resolver clientIP.ResolverI) *IPStatsHandler {
	if resolver == nil {
		resolver = clientIP.NewDefaultResolver()
	}
	return &IPStatsHandler{
		service:  service,
		resolver: resolver,
	}
}

// Collect resolves the client IP through the trusted-proxy resolver, skips CIDR-filtered addresses and enqueues the rest.
func (handler *IPStatsHandler) Collect(responseWriter http.ResponseWriter, request *http.Request) {
	addr, err := handler.resolver.ClientIP(request)
	if err != nil {
		log.Printf("could not resolve client ip: %v", err)
		responseWriter.WriteHeader(http.StatusBadRequest)
		return
	}
	ipFromAddress := addr.String()
	if handler.service.GetFilter().Filter(ipFromAddress) {
		log.Printf("ip address %s is filtered", ipFromAddress)
		responseWriter.WriteHeader(http.StatusNoContent)
		return
	}
	log.Println("ip address", ipFromAddress)
	handler.service.Collect(request.Context(), ipFromAddress)
}
