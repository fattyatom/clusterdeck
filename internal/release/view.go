package release

import (
	"fmt"
	"time"

	"github.com/fattyatom/clusterdeck/internal/platform"
	"github.com/fattyatom/clusterdeck/internal/verify"
)

// Mark is a status with a sign that tells it apart without colour.
type Mark struct {
	platform.Status
	Icon string `json:"icon"`
}

func mark(icon, text string, tone platform.Tone) Mark {
	return Mark{Status: platform.Status{Text: text, Tone: tone}, Icon: icon}
}

// Shown is a release as the pages show it. It is worked out when asked for, and never stored.
type Shown struct {
	Release
	Status Mark `json:"status"`
	// Current says that its application runs this release: the newest one whose
	// manifests were applied, not one under way or blocked.
	Current bool `json:"current"`
	// CheckText says what the check of an applied release still waits for, or why it did not pass.
	CheckText string       `json:"checkText,omitempty"`
	Events    []ShownEvent `json:"events"`
}

type ShownEvent struct {
	Event
	Text string `json:"text"`
}

var stateMarks = map[State]Mark{
	StateBackingUp:  mark("●", "backing up", platform.Info),
	StateRollingOut: mark("●", "rolling out", platform.Info),
	StateRetrying:   mark("!", "retrying", platform.Warn),
	StateBlocked:    mark("✕", "blocked", platform.Bad),
	StateFailed:     mark("✕", "failed", platform.Bad),
	StateApplied:    mark("✓", "applied", platform.Good),
	StateSuperseded: mark("–", "superseded", platform.Muted),
	StateReverted:   mark("↺", "reverted", platform.Warn),
}

var checkMarks = map[verify.State]Mark{
	verify.RollingOut:     mark("●", "checking", platform.Info),
	verify.Verifying:      mark("●", "checking", platform.Info),
	verify.Good:           mark("✓", "checks passed", platform.Good),
	verify.Failed:         mark("✕", "checks failed", platform.Bad),
	verify.Unverifiable:   mark("?", "can't be verified", platform.Warn),
	verify.NothingToCheck: mark("✓", "nothing to check", platform.Good),
	verify.Parked:         mark("–", "parked", platform.Muted),
	verify.ConfigOnly:     mark("–", "config only", platform.Muted),
}

var eventTexts = map[string]string{
	EventMerged:            "merged",
	EventSynced:            "synced again",
	EventBackedUp:          "data saved",
	EventRestored:          "data restored",
	EventRollbackAsked:     "rollback asked for",
	EventRollbackHeld:      "not rolled back automatically",
	EventCheckGood:         checkMarks[verify.Good].Text,
	EventCheckFailed:       checkMarks[verify.Failed].Text,
	EventCheckUnverifiable: checkMarks[verify.Unverifiable].Text,
	EventCheckNothing:      checkMarks[verify.NothingToCheck].Text,
	EventCheckParked:       checkMarks[verify.Parked].Text,
	EventCheckConfigOnly:   checkMarks[verify.ConfigOnly].Text,
}

// status judges an applied release by its health check, once that has something to say.
func (r *Release) status() Mark {
	if r.State == StateApplied && r.Check != nil {
		if m, ok := checkMarks[r.Check.State]; ok {
			m.Text = "applied · " + m.Text
			return m
		}
	}
	m, ok := stateMarks[r.State]
	if !ok {
		return mark("?", string(r.State), platform.Muted)
	}
	if r.State == StateRetrying && r.Retry != nil {
		m.Text = fmt.Sprintf("%s %d", m.Text, r.Retry.Count)
		if r.Retry.Limit > 0 {
			m.Text += fmt.Sprintf("/%d", r.Retry.Limit)
		}
	}
	return m
}

func (e Event) text() string {
	if text, ok := eventTexts[e.State]; ok {
		return text
	}
	if m, ok := stateMarks[State(e.State)]; ok {
		return m.Text
	}
	return e.State
}

// shown prepares releases, newest first, for the pages.
func shown(view []Release, now time.Time) []Shown {
	out := make([]Shown, len(view))
	running := map[string]bool{}
	for i, r := range view {
		s := Shown{Release: r, Status: r.status(), Events: make([]ShownEvent, len(r.Events))}
		if (r.State == StateApplied || r.State == StateFailed) && !running[r.Application] {
			s.Current, running[r.Application] = true, true
		}
		if r.State == StateApplied && r.Check != nil {
			s.CheckText = r.Check.text(now)
		}
		for j, e := range r.Events {
			s.Events[j] = ShownEvent{Event: e, Text: e.text()}
		}
		out[i] = s
	}
	return out
}
