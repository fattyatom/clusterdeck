package rollback

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/fattyatom/clusterdeck/internal/gitops"
)

// Reader is what a rollback still reads from git with clusterdeck's own access.
type Reader interface {
	RolledBackSince(ctx context.Context, src gitops.Source, app, since string) (bool, error)
}

// Client asks a rollback service for what clusterdeck would otherwise write.
type Client struct {
	Reader
	URL string
	// TokenFile holds the token of clusterdeck's account. Kubernetes replaces
	// it before it expires, so it is read for every request.
	TokenFile string
	Logger    *slog.Logger
}

// refusal is a gitops error the service answered with, in its own words.
type refusal struct {
	said string
	kind error
}

func (r refusal) Error() string { return r.said }
func (r refusal) Unwrap() error { return r.kind }

var httpClient = &http.Client{
	// Longer than the service works on one rollback, so its answer is not missed.
	Timeout: workTime + 10*time.Second,
	// The token is for the service alone.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (c *Client) OpenRollback(ctx context.Context, req gitops.Request) (*gitops.PullRequest, error) {
	return c.ask(ctx, request(gitops.RestoreRequest{Request: req}))
}

func (c *Client) RollBack(ctx context.Context, req gitops.RestoreRequest) (*gitops.PullRequest, error) {
	r := request(req)
	r.Merge = true
	return c.ask(ctx, r)
}

func (c *Client) RollBackStack(ctx context.Context, r gitops.StackRequest) (*gitops.PullRequest, error) {
	return c.ask(ctx, Request{Stack: r.Name, From: r.From, To: r.To, Snapshot: r.Backup, DataOnly: r.To == "", User: r.User, Auto: r.Auto, Reason: r.Reason, Merge: true})
}

func request(r gitops.RestoreRequest) Request {
	return Request{
		Application: r.App, From: r.FromRevision, To: r.ToRevision, User: r.User, Auto: r.Auto, Reason: r.Reason,
		Release: r.ReleaseID, Snapshot: r.Snapshot, DataOnly: r.DataOnly,
	}
}

func (c *Client) ask(ctx context.Context, r Request) (*gitops.PullRequest, error) {
	token, err := os.ReadFile(c.TokenFile)
	if err != nil {
		c.Logger.Error("rollback service token not read", "error", err.Error())
		return nil, errors.New("clusterdeck has no token for the rollback service")
	}
	body, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.URL, "/")+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		c.Logger.Error("rollback service did not answer", "error", err.Error())
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" {
			return nil, errors.New("the rollback service could not be reached, so nothing was changed")
		}
		return nil, errors.New("the rollback service did not answer in full; look on GitHub for an open pull request before you try again")
	}
	defer resp.Body.Close()
	raw := io.LimitReader(resp.Body, 1<<20)
	if resp.StatusCode != http.StatusOK {
		var f failure
		if json.NewDecoder(raw).Decode(&f) != nil || f.Error == "" {
			return nil, fmt.Errorf("the rollback service answered HTTP %d", resp.StatusCode)
		}
		if kind := kinds[f.Kind]; kind != nil {
			return nil, refusal{said: f.Error, kind: kind}
		}
		return nil, fmt.Errorf("rollback service: %s", f.Error)
	}
	var a answer
	if err := json.NewDecoder(raw).Decode(&a); err != nil || a.Number == 0 {
		return nil, errors.New("the rollback service gave an answer without a pull request; look on GitHub before you try again")
	}
	return &gitops.PullRequest{Number: a.Number, URL: a.URL, Branch: a.Branch, Existing: a.Existing, Unmerged: a.Unmerged}, nil
}
