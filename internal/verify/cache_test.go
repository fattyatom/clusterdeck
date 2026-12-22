package verify

import (
	"context"
	"testing"
	"time"
)

type countedPolicies struct {
	calls int
	err   error
}

func (c *countedPolicies) Policy(context.Context) (Policy, error) {
	c.calls++
	return Policy{Apps: map[string]Contract{"a": {Slug: "a"}}}, c.err
}

func TestPolicyIsReadOncePerTTLAndAFailureIsNotKept(t *testing.T) {
	clock := started
	src := &countedPolicies{err: errDown}
	c := &CachedPolicy{Source: src, Now: func() time.Time { return clock }}
	if _, err := c.Policy(context.Background()); err == nil {
		t.Fatal("the failure must be returned")
	}
	src.err = nil
	for range 3 {
		if p, err := c.Policy(context.Background()); err != nil || p.For("a").Slug != "a" {
			t.Fatalf("policy = %+v, %v", p, err)
		}
	}
	if src.calls != 2 {
		t.Fatalf("read %d times, want once after the failure", src.calls)
	}
	clock = clock.Add(PolicyTTL)
	c.Policy(context.Background())
	if src.calls != 3 {
		t.Fatal("a changed policy is never seen")
	}
}
