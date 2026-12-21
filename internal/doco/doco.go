// Package doco reads deployments, runs and scheduled jobs from a doco-cd
// instance. It only sends GET requests.
package doco

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

var (
	ErrNotConfigured = errors.New("no doco-cd configured")
	ErrUnauthorized  = errors.New("doco-cd rejected the API key")
	ErrForbidden     = errors.New("the doco-cd API key lacks a permission")
	ErrNotFound      = errors.New("not found in doco-cd")
	ErrUnavailable   = errors.New("doco-cd did not answer")
)

const (
	apiPath      = "/v1/api"
	keyHeader    = "x-api-key"
	maxBodyBytes = 32 << 20
	timeout      = 30 * time.Second
)

type Client struct {
	URL  string
	Key  string
	HTTP *http.Client
}

type envelope struct {
	Content json.RawMessage `json:"content"`
	Error   string          `json:"error"`
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	if c.URL == "" || c.Key == "" {
		return ErrNotConfigured
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.URL, "/")+apiPath+path, nil)
	if err != nil {
		return fmt.Errorf("%w: its URL is not valid", ErrNotConfigured)
	}
	req.Header.Set(keyHeader, c.Key)
	resp, err := c.client().Do(req)
	if err != nil {
		return unreachable(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return unreachable(err)
	}
	var env envelope
	decodeErr := json.Unmarshal(raw, &env)
	if resp.StatusCode != http.StatusOK {
		return refusal(resp.StatusCode, mask(env.Error))
	}
	if decodeErr != nil || json.Unmarshal(env.Content, out) != nil {
		return fmt.Errorf("%w: the answer is not a doco-cd API response", ErrUnavailable)
	}
	return nil
}

// Go forwards custom headers across redirects, which would hand the API key to
// another host.
func (c *Client) client() *http.Client {
	h := http.Client{Timeout: timeout}
	if c.HTTP != nil {
		h = *c.HTTP
	}
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &h
}

// refusal maps an error answer. Only doco-cd's own 404 carries a message; a bare
// one means the route does not exist, which is how a doco-cd without API keys
// answers.
func refusal(status int, message string) error {
	switch {
	case status == http.StatusUnauthorized:
		return ErrUnauthorized
	case status == http.StatusForbidden:
		return ErrForbidden
	case status == http.StatusNotFound && message != "":
		return fmt.Errorf("%w: %s", ErrNotFound, message)
	case status == http.StatusNotFound:
		return fmt.Errorf("%w: its API is not enabled", ErrUnavailable)
	case message != "":
		return fmt.Errorf("%w: HTTP %d: %s", ErrUnavailable, status, message)
	}
	return fmt.Errorf("%w: HTTP %d", ErrUnavailable, status)
}

// unreachable keeps the reason and drops the address, because these errors reach
// the browser.
func unreachable(err error) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	var (
		timedOut net.Error
		dns      *net.DNSError
		op       *net.OpError
	)
	reason := "the request failed"
	switch {
	case errors.As(err, &timedOut) && timedOut.Timeout():
		reason = "timed out"
	case errors.As(err, &dns):
		reason = "its host name does not resolve"
	case errors.As(err, &op):
		reason = op.Err.Error()
	}
	return fmt.Errorf("%w: %s", ErrUnavailable, reason)
}
