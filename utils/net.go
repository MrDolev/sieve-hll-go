// Package utils holds small request helpers that read only the TCP peer, never client-controlled forwarded headers.
package utils

import (
	"fmt"
	"net"
	"net/http"
)

// GetIPv4fromRequestRemoteAddr returns the TCP peer address of the request; forwarded headers are resolved by internal/client_ip instead.
func GetIPv4fromRequestRemoteAddr(request *http.Request) (string, error) {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil {
		return "", fmt.Errorf("error to process request %s", err)
	}
	ipFromAddress := net.ParseIP(host)
	if ipFromAddress == nil {
		return "", fmt.Errorf("error to parsing hostname %s", err)
	}
	return ipFromAddress.String(), nil
}
