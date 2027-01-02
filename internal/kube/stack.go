package kube

import (
	"time"

	"github.com/fattyatom/clusterdeck/internal/platform"
)

// Stack is what an App has instead of Argo CD applications when doco-cd deploys
// it. Its Namespace is then the name of the stack.
type Stack struct {
	Status     platform.Status `json:"status"`
	Revision   string          `json:"revision"`
	DeployedAt *time.Time      `json:"deployedAt"`
	// Failed is the last deployment, when that did not work.
	Failed *StackNote `json:"failed"`
	// Check is how the health check of the version that runs stands, if it was watched.
	Check *StackCheck `json:"check,omitempty"`
	// Auto says what is known of an app that is rolled back without a person.
	Auto *StackNote `json:"auto"`
	// CanRollBack says that the user asking may, and that git has its versions.
	CanRollBack bool `json:"canRollBack"`
}

// StackNote has no time when it is about nothing that happened.
type StackNote struct {
	At   *time.Time `json:"at"`
	Text string     `json:"text"`
}

type StackCheck struct {
	Status platform.Status `json:"status"`
	Icon   string          `json:"icon"`
	// Text says what it waits for, or why it did not pass.
	Text    string        `json:"text,omitempty"`
	Signals []StackSignal `json:"signals"`
}

type StackSignal struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Detail string `json:"detail"`
}
