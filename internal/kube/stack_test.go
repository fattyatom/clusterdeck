package kube

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAStackThatWasNotWatchedHasNoCheck(t *testing.T) {
	for want, s := range map[bool]Stack{false: {}, true: {Check: &StackCheck{Icon: "✓", Signals: []StackSignal{}}}} {
		raw, err := json.Marshal(s)
		if err != nil || strings.Contains(string(raw), `"check"`) != want {
			t.Errorf("%s, %v: want a check %v", raw, err, want)
		}
		if want && !strings.Contains(string(raw), `"signals":[]`) {
			t.Errorf("%s: the page needs a list of signals, also an empty one", raw)
		}
	}
}
