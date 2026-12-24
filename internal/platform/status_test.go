package platform

import (
	"encoding/json"
	"testing"
)

func TestStatusIsSentAsTextAndTone(t *testing.T) {
	got, err := json.Marshal(Status{Text: "Ready", Tone: Good})
	if want := `{"text":"Ready","tone":"good"}`; err != nil || string(got) != want {
		t.Fatalf("%s, %v, want %s", got, err, want)
	}
}
