package release

import "github.com/fattyatom/clusterdeck/internal/platform"

// Shared is the release in the shape it has in common with versions of Docker apps.
func (r Release) Shared() platform.Release {
	out := platform.Release{
		ID: r.ID, Platform: platform.Kubernetes, ReleasedAs: r.Application, Revision: r.Revision,
		At: r.StartedAt, State: string(r.State), Message: r.Message, Images: r.Images,
	}
	if r.Merged != nil {
		out.Title, out.URL, out.By = r.Merged.Title, r.Merged.URL, r.Merged.By
	}
	return out
}
