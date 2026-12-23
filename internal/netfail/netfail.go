// Package netfail words a failed request for the browser: the reason,
// never the address, which may be internal.
package netfail

import (
	"errors"
	"net"
	"net/url"
	"strings"
	"syscall"
)

// Reason says why a request got no answer.
func Reason(err error) string {
	var (
		timedOut net.Error
		dns      *net.DNSError
	)
	switch {
	case errors.As(err, &timedOut) && timedOut.Timeout():
		return "timed out"
	case errors.As(err, &dns):
		return "its host name does not resolve"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	}
	return "the request failed"
}

// Text is err's message with a failed request in it cut down to its reason.
func Text(err error) string {
	var failed *url.Error
	if !errors.As(err, &failed) {
		return err.Error()
	}
	return strings.ReplaceAll(err.Error(), failed.Error(), Reason(failed))
}
