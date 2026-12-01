// Command sieve-hll-go serves the collect endpoint, resolving client IPs through trusted proxies and counting unique addresses in Redis HyperLogLog.
package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	clientip "github.com/mrdolev/sieve-hll-go/internal/client_ip"
	"github.com/mrdolev/sieve-hll-go/internal/collector"
	ip_stats "github.com/mrdolev/sieve-hll-go/internal/ip_stats"
	netfilter "github.com/mrdolev/sieve-hll-go/internal/net_filter"
	router "github.com/mrdolev/sieve-hll-go/internal/router"
	"github.com/mrdolev/sieve-hll-go/internal/storage"
	"github.com/redis/go-redis/v9"
)

func main() {
	addr := getEnv("REDIS_ADDR", "localhost:6379")
	password := getEnv("REDIS_PASSWORD", "")
	db := getEnvInt("REDIS_DB", 0)
	proto := getEnvInt("REDIS_PROTOCOL", 2)
	cidr, err := getEnvCIDR("CIDR")
	if err != nil {
		log.Fatalf("error to parse configuration: %s", err)
	}
	trustedProxies, err := getEnvCIDR("TRUSTED_PROXIES")
	if err != nil {
		log.Fatalf("error to parse configuration: %s", err)
	}
	// NewResolver owns the trust rules (including rejecting 0.0.0.0/0); log only an accepted list.
	resolver, err := clientip.NewResolver(trustedProxies)
	if err != nil {
		log.Fatalf("error to parse configuration: TRUSTED_PROXIES: %s", err)
	}
	if len(trustedProxies) == 0 {
		log.Println("trusted proxies: none")
	} else {
		log.Printf("trusted proxies: %v", trustedProxies)
	}

	redisClient := redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: password,
		DB:       db,
		Protocol: proto,
	})

	sharedStorage := storage.NewRedisClient(redisClient)
	ipStatsRepo := ip_stats.NewIPStatsRepo(sharedStorage)

	var collector collector.CollectorI = collector.NewCollector(
		ipStatsRepo,
		1000,
		5*time.Second,
	)

	defer collector.Close()

	var netFilter netfilter.NetFilterI = netfilter.NewNetFilter(cidr)
	var ipStatsService ip_stats.IPStatsServiceI = ip_stats.NewIPStatsService(collector, netFilter)
	var handler ip_stats.IPStatsHandlerI = ip_stats.NewHandler(ipStatsService, resolver)

	serverPort := getEnvInt("SERVER_PORT", 8080)
	serverPath := getEnv("SERVER_PATH", "/")

	mux := http.NewServeMux()

	r := router.NewRouter(handler, mux)
	r.Collect(serverPath)

	server := &http.Server{
		Addr:    fmt.Sprintf(":%d", serverPort),
		Handler: mux,
	}

	log.Println("server is started")
	if err := server.ListenAndServe(); err != nil {
		log.Fatalf("error to start web server: %s", err)
	}
}

func getEnv(key, fallback string) string {
	value := os.Getenv(key)
	if value != "" {
		return value
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	value, err := strconv.Atoi(os.Getenv(key))
	if err == nil && value >= 0 {
		return value
	}
	return fallback
}

func getEnvList(key string, fallback []string) []string {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	return strings.Split(value, ",")
}

func getEnvCIDR(key string) ([]string, error) {
	cidr, err := netfilter.NormalizeCIDR(getEnvList(key, []string{}))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	return cidr, nil
}
