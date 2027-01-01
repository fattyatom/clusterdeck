package release

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fattyatom/clusterdeck/internal/platform"
	"github.com/fattyatom/clusterdeck/internal/verify"
)

func TestAReleaseSaysHowItStands(t *testing.T) {
	check := func(s verify.State) *Check { return &Check{State: s} }
	for name, tc := range map[string]struct {
		r    Release
		icon string
		text string
		tone platform.Tone
	}{
		"backing up":          {Release{State: StateBackingUp, Retry: &Retry{Count: 1, Limit: 2}}, "●", "backing up", platform.Info},
		"rolling out":         {Release{State: StateRollingOut}, "●", "rolling out", platform.Info},
		"retrying":            {Release{State: StateRetrying}, "!", "retrying", platform.Warn},
		"retrying, limited":   {Release{State: StateRetrying, Retry: &Retry{Count: 3, Limit: 10}}, "!", "retrying 3/10", platform.Warn},
		"retrying, unlimited": {Release{State: StateRetrying, Retry: &Retry{Count: 3}}, "!", "retrying 3", platform.Warn},
		"blocked":             {Release{State: StateBlocked}, "✕", "blocked", platform.Bad},
		"failed":              {Release{State: StateFailed}, "✕", "failed", platform.Bad},
		"applied":             {Release{State: StateApplied}, "✓", "applied", platform.Good},
		"superseded":          {Release{State: StateSuperseded}, "–", "superseded", platform.Muted},
		"reverted":            {Release{State: StateReverted, Check: check(verify.Failed)}, "↺", "reverted", platform.Warn},
		"unknown":             {Release{State: "new"}, "?", "new", platform.Muted},
		"settling":            {Release{State: StateApplied, Check: check(verify.RollingOut)}, "●", "applied · checking", platform.Info},
		"checking":            {Release{State: StateApplied, Check: check(verify.Verifying)}, "●", "applied · checking", platform.Info},
		"passed":              {Release{State: StateApplied, Check: check(verify.Good)}, "✓", "applied · checks passed", platform.Good},
		"checks failed":       {Release{State: StateApplied, Check: check(verify.Failed)}, "✕", "applied · checks failed", platform.Bad},
		"unverifiable":        {Release{State: StateApplied, Check: check(verify.Unverifiable)}, "?", "applied · can't be verified", platform.Warn},
		"runs nothing":        {Release{State: StateApplied, Check: check(verify.NothingToCheck)}, "✓", "applied · nothing to check", platform.Good},
		"config only":         {Release{State: StateApplied, Check: check(verify.ConfigOnly)}, "–", "applied · config only", platform.Muted},
		"parked":              {Release{State: StateApplied, Check: check(verify.Parked)}, "–", "applied · parked", platform.Muted},
		"no verdict":          {Release{State: StateApplied, Check: check(CheckReplaced)}, "✓", "applied", platform.Good},
	} {
		if got := tc.r.status(); got != mark(tc.icon, tc.text, tc.tone) {
			t.Errorf("%s = %+v", name, got)
		}
	}
}

func TestTheTimelineNamesEveryEvent(t *testing.T) {
	for state, want := range map[string]string{
		EventMerged: "merged", EventSynced: "synced again", EventBackedUp: "data saved", EventRestored: "data restored",
		EventRollbackAsked: "rollback asked for", EventRollbackHeld: "not rolled back automatically",
		EventCheckGood: "checks passed", EventCheckFailed: "checks failed", EventCheckUnverifiable: "can't be verified",
		EventCheckNothing: "nothing to check", EventCheckParked: "parked", EventCheckConfigOnly: "config only",
		string(StateRollingOut): "rolling out", "new": "new",
	} {
		if got := (Event{State: state}).text(); got != want {
			t.Errorf("%s = %q, want %q", state, got, want)
		}
	}
}

func TestOneReleaseOfAnApplicationIsCurrent(t *testing.T) {
	list := shown([]Release{
		{ID: "a3", Application: "a", State: StateBlocked, Events: []Event{{State: EventMerged}}},
		{ID: "a2", Application: "a", State: StateFailed},
		{ID: "b2", Application: "b", State: StateReverted},
		{ID: "b1", Application: "b", State: StateApplied},
		{ID: "a1", Application: "a", State: StateApplied},
		{ID: "c1", Application: "c", State: StateRollingOut},
	}, now)
	var current []string
	for _, r := range list {
		if r.Current {
			current = append(current, r.ID)
		}
	}
	if got := strings.Join(current, " "); got != "a2 b1" {
		t.Errorf("current = %q, want a2 b1", got)
	}

	raw, err := json.Marshal(list[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"id":"a3"`, `"status":{"text":"blocked","tone":"bad","icon":"✕"}`, `"text":"merged"`, `"state":"merged"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("%s misses %s", raw, want)
		}
	}
	if raw, _ := json.Marshal(list[1]); !strings.Contains(string(raw), `"events":[]`) {
		t.Errorf("no events must be an empty list: %s", raw)
	}
}
