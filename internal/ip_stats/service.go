package ip_stats

import (
	"context"
	"log"

	"github.com/mrdolev/sieve-hll-go/internal/collector"
	netfilter "github.com/mrdolev/sieve-hll-go/internal/net_filter"
)

// IPStatsServiceI enqueues resolved client IPs for counting and exposes the CIDR filter applied before collection.
type IPStatsServiceI interface {
	Collect(ctx context.Context, ip string)
	GetFilter() netfilter.NetFilterI
}

// IPStatsService implements IPStatsServiceI on top of a batching collector and a CIDR filter.
type IPStatsService struct {
	collector collector.CollectorI
	filter    netfilter.NetFilterI
}

// NewIPStatsService builds the service from a collector that batches writes and the CIDR filter used by the handler.
func NewIPStatsService(collector collector.CollectorI, filter netfilter.NetFilterI) *IPStatsService {
	return &IPStatsService{
		collector: collector,
		filter:    filter,
	}
}

// Collect enqueues an already resolved and validated client IP; the collector flushes it to Redis in batches.
func (service *IPStatsService) Collect(ctx context.Context, ip string) {
	log.Printf("start to collect from service - %s \n", ip)
	service.collector.Enqueue(ip)
}

// GetFilter returns the CIDR filter so the handler can skip excluded addresses before collecting them.
func (service *IPStatsService) GetFilter() netfilter.NetFilterI {
	return service.filter
}
