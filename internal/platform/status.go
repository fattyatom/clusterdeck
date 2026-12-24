package platform

// Tone says how serious a status is. The pages turn it into a colour.
type Tone string

const (
	Good  Tone = "good"
	Info  Tone = "info"
	Warn  Tone = "warn"
	Bad   Tone = "bad"
	Muted Tone = "muted"
)

// Status is what a page says about an item, worked out here so that every page
// says the same.
type Status struct {
	Text string `json:"text"`
	Tone Tone   `json:"tone"`
}
