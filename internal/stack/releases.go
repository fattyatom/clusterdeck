package stack

import (
	"context"
	"slices"

	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/platform"
)

// Releases lists the versions of a stack in the shape they have in common with
// releases of Kubernetes apps, newest first.
func (r *Rollbacks) Releases(ctx context.Context, name string) ([]platform.Release, error) {
	versions, err := r.Versions(ctx, name)
	if err != nil {
		return nil, err
	}
	running := slices.IndexFunc(versions, func(v gitops.StackVersion) bool { return v.Running })
	out := make([]platform.Release, 0, len(versions))
	for i, v := range versions {
		state := platform.Merged
		switch {
		case i == running:
			state = platform.Applied
		case running >= 0 && i > running:
			state = platform.Superseded
		}
		out = append(out, platform.Release{
			ID: v.Revision, Platform: platform.Docker, ReleasedAs: gitops.StackApp(name), Revision: v.Revision,
			Title: v.Title, URL: r.From.RepoURL + "/commit/" + v.Revision, At: v.At, State: state, Images: v.Images,
		})
	}
	return out, nil
}
