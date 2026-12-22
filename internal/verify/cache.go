package verify

import (
	"context"
	"sync"
	"time"
)

const PolicyTTL = 5 * time.Minute

// CachedPolicy spares the GitHub rate limit when many releases are checked.
type CachedPolicy struct {
	Source PolicySource
	Now    func() time.Time

	mu     sync.Mutex
	policy Policy
	at     time.Time
}

func (c *CachedPolicy) Policy(ctx context.Context) (Policy, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	if !c.at.IsZero() && now().Sub(c.at) < PolicyTTL {
		return c.policy, nil
	}
	policy, err := c.Source.Policy(ctx)
	if err != nil {
		return Policy{}, err
	}
	c.policy, c.at = policy, now()
	return policy, nil
}
