// Package rollback is the service that writes rollbacks to git for a
// clusterdeck without write access, and that clusterdeck's client of it.
package rollback

import (
	"errors"

	"github.com/fattyatom/clusterdeck/internal/gitops"
)

const (
	path         = "/v1/rollbacks"
	maxBodyBytes = 16 << 10
)

// Request is all a clusterdeck may choose. Where the application lives in git
// is not part of it: the service reads that from Argo CD, or from doco-cd's deployment file.
type Request struct {
	Application string `json:"application,omitempty"`
	// Stack is asked for instead of an application: one that doco-cd deploys.
	Stack string `json:"stack,omitempty"`
	From  string `json:"from"`
	To    string `json:"to,omitempty"`
	User  string `json:"user,omitempty"`
	// Auto and Reason are of a rollback nobody asked for. It is only merged for
	// what the service lists as such.
	Auto   bool   `json:"auto,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Release and Snapshot put data back too, or alone with DataOnly. For a stack
	// Snapshot is a gitops.Backup, and there is no release.
	Release  string `json:"release,omitempty"`
	Snapshot string `json:"snapshot,omitempty"`
	DataOnly bool   `json:"dataOnly,omitempty"`
	Merge    bool   `json:"merge,omitempty"`
}

type answer struct {
	Number   int    `json:"number"`
	URL      string `json:"url"`
	Branch   string `json:"branch"`
	Existing bool   `json:"existing,omitempty"`
	Unmerged string `json:"unmerged,omitempty"`
}

type failure struct {
	Error string `json:"error"`
	// Kind names the gitops error of a refused request, and is empty otherwise.
	Kind string `json:"kind,omitempty"`
}

var kinds = map[string]error{
	"invalid":     gitops.ErrInvalid,
	"unsupported": gitops.ErrUnsupported,
	"no-change":   gitops.ErrNoChange,
	"exists":      gitops.ErrExists,
}

func kindOf(err error) string {
	for kind, known := range kinds {
		if errors.Is(err, known) {
			return kind
		}
	}
	return ""
}
