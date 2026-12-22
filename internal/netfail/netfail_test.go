package netfail

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"syscall"
	"testing"
)

func TestTextKeepsTheReasonAndDropsTheAddress(t *testing.T) {
	dial := func(err error) error { return &net.OpError{Op: "dial", Net: "tcp", Err: err} }
	request := func(err error) error {
		return fmt.Errorf("list nodes: %w", &url.Error{Op: "Get", URL: "https://10.0.0.1:443/api", Err: err})
	}
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"refused", request(dial(os.NewSyscallError("connect", syscall.ECONNREFUSED))), "list nodes: connection refused"},
		{"too slow", request(context.DeadlineExceeded), "list nodes: timed out"},
		{"no such host", request(dial(&net.DNSError{Err: "no such host", Name: "db.internal", IsNotFound: true})), "list nodes: its host name does not resolve"},
		{"anything else", request(errors.New("tls: bad certificate for 10.0.0.1")), "list nodes: the request failed"},
		{"not a request", errors.New("list nodes: forbidden"), "list nodes: forbidden"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Text(tc.err); got != tc.want {
				t.Fatalf("Text(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}
