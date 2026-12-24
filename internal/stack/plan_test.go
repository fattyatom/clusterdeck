package stack

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/platform"
)

func v(revision, image string, at time.Time, change ...func(*gitops.StackVersion)) gitops.StackVersion {
	out := gitops.StackVersion{Revision: revision + "0000", Title: "to " + image, At: at, Images: []string{image + "@sha256:0123", "redis:8"}, Restores: true}
	for _, c := range change {
		c(&out)
	}
	return out
}

func plan(t *testing.T, r *Rollbacks) platform.RollbackPlan {
	t.Helper()
	p, err := r.Plan(ctx, "testing-shop")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func ids[T any](list []T, id func(T) string) string {
	var out []string
	for _, x := range list {
		out = append(out, id(x))
	}
	return strings.Join(out, " ")
}

func versions(p platform.RollbackPlan) string {
	return ids(p.Versions, func(v platform.Version) string {
		s := v.Name
		if v.Blocked {
			s += "(blocked)"
		}
		if v.Chosen {
			s += "*"
		}
		return s
	})
}

func data(v platform.Version) string {
	return ids(v.Data, func(d platform.DataCopy) string {
		s := d.Name[:4]
		if d.Version != "" {
			s += "(" + d.Version + ")"
		}
		if d.Chosen {
			s += "*"
		}
		return s
	})
}

func TestThePlanListsEveryVersionButTheNewest(t *testing.T) {
	r, git := newRollbacks()
	plain := func(v *gitops.StackVersion) { v.Restores = false }
	git.versions = []gitops.StackVersion{
		v("ccccccc", "shop:3", taken, plain),
		v("bbbbbbb", "shop:2", taken.Add(-time.Hour), plain, func(v *gitops.StackVersion) { v.Blocked, v.Running = "it moved", true }),
		v("aaaaaaa", "shop:1", taken.Add(-2*time.Hour), plain, func(v *gitops.StackVersion) { v.Running, v.Review = true, "its entry changed" }),
		v("9999999", "shop:0", taken.Add(-3*time.Hour), plain),
	}
	p := plan(t, r)
	if p.Title != "Roll back" || p.Confirm != "testing-shop" || p.From != "ccccccc0000" || p.Note != "" || git.deployed != "2222222" {
		t.Errorf("%+v, deployed %q", p, git.deployed)
	}
	if got := versions(p); got != "bbbbbbb(blocked) aaaaaaa* 9999999" {
		t.Fatalf("versions = %s", got)
	}
	blocked, first := p.Versions[0], p.Versions[1]
	if blocked.Note != "can't be rolled back to: it moved" || first.Note != "running now" || p.Versions[2].Note != "" {
		t.Errorf("notes = %q, %q, %q", blocked.Note, first.Note, p.Versions[2].Note)
	}
	if first.ID != "aaaaaaa0000" || first.Title != "to shop:1" || !first.At.Equal(taken.Add(-2*time.Hour)) || !slices.Equal(first.Images, []string{"shop:1", "redis:8"}) {
		t.Errorf("%+v", first)
	}
	if !strings.HasSuffix(first.Merge, "leaves it for you to merge: its entry changed.") || !strings.Contains(p.Versions[2].Merge, "merges it right away") {
		t.Errorf("merge = %q, %q", first.Merge, p.Versions[2].Merge)
	}
	if data(first) != "Keep*" || first.DataNote != "" || !strings.Contains(first.Data[0].Warnings[0], "stays as it is now") {
		t.Errorf("an app without a restore step: %+v", first)
	}
	r.Docker = fakeDocker{err: errors.New("down")}
	if p := plan(t, r); len(p.Versions) != 3 || p.Note != "" || git.deployed != "" {
		t.Errorf("without doco-cd: %+v, deployed %q", p, git.deployed)
	}
}

func TestTheDataComesBackWithTheVersion(t *testing.T) {
	r, git := newRollbacks()
	replaced := taken.Add(-time.Hour)
	git.versions = []gitops.StackVersion{
		v("ccccccc", "shop:3", replaced),
		v("bbbbbbb", "shop:2", taken.Add(-5*time.Hour), func(v *gitops.StackVersion) { v.CopiedAt = &replaced }),
		v("aaaaaaa", "shop:1", taken.Add(-9*time.Hour)),
		v("9999999", "shop:0", taken.Add(-10*time.Hour), func(v *gitops.StackVersion) { v.Restores = false }),
	}
	at := func(ago time.Duration) doco.Backup {
		return doco.Backup{Start: taken.Add(-ago), End: taken.Add(time.Minute - ago)}
	}
	r.Docker = fakeDocker{backups: []doco.Backup{at(0), at(55 * time.Minute), at(2 * time.Hour)}}
	p := plan(t, r)
	if got := versions(p); got != "Stay on the current version bbbbbbb* aaaaaaa 9999999" {
		t.Fatalf("versions = %s", got)
	}
	for i, want := range []string{
		"Back(shop:3) Back Back(shop:2)",
		"Keep From(shop:2)* Back(shop:3) Back Back(shop:2)",
		"Keep* Back(shop:3) Back Back(shop:2)",
		"Keep*",
	} {
		if got := data(p.Versions[i]); got != want {
			t.Errorf("data of %s = %s, want %s", p.Versions[i].Name, got, want)
		}
	}
	alone, with, older := p.Versions[0].Data, p.Versions[1].Data, p.Versions[2].Data
	if p.Versions[0].ID != "" || alone[0].ID != backup[:20]+"/2026-01-02T03:05:05Z" || with[1].ID != gitops.BeforeUpdate || !with[1].At.Equal(replaced) {
		t.Errorf("ids = %q, %q, at %v", alone[0].ID, with[1].ID, with[1].At)
	}
	if strings.Contains(alone[0].Warnings[0], "version and settings") || !strings.Contains(with[2].Warnings[0], "version and settings") {
		t.Errorf("warnings = %v, %v", alone[0].Warnings, with[2].Warnings)
	}
	for name, tc := range map[string]struct {
		d    platform.DataCopy
		want int
	}{"the current version": {alone[0], 1}, "a newer one": {with[2], 2}, "not certain": {with[3], 1}, "its own": {with[4], 1}, "one in between": {older[3], 2}} {
		if len(tc.d.Warnings) != tc.want {
			t.Errorf("a backup from %s: %v", name, tc.d.Warnings)
		}
	}
	if !strings.Contains(with[2].Warnings[1], "from a newer version, shop:3.") {
		t.Errorf("warning = %v", with[2].Warnings)
	}
	if p.Versions[3].DataNote == "" || p.Versions[2].DataNote != "" {
		t.Errorf("data notes = %q, %q", p.Versions[3].DataNote, p.Versions[2].DataNote)
	}
}

func TestThePlanSaysWhatIsMissing(t *testing.T) {
	r, git := newRollbacks()
	one := []gitops.StackVersion{v("ccccccc", "shop:3", taken.Add(-time.Hour))}
	for name, tc := range map[string]struct {
		versions []gitops.StackVersion
		docker   fakeDocker
		note     string
		want     string
	}{
		"no version":             {[]gitops.StackVersion{}, fakeDocker{}, "no version of testing-shop", ""},
		"no earlier version":     {[]gitops.StackVersion{{Revision: "ccccccc"}}, fakeDocker{}, "no earlier version of testing-shop", ""},
		"only backups":           {one, fakeDocker{}, "", "Stay on the current version*"},
		"no backup":              {one, fakeDocker{backups: []doco.Backup{}}, "remembers no backup", ""},
		"backups can't be read":  {one, fakeDocker{err: errors.New("no usable answer")}, "could not be read: no usable answer", ""},
		"every version is moved": {append(slices.Clone(one), v("bbbbbbb", "shop:2", taken.Add(-2*time.Hour), func(v *gitops.StackVersion) { v.Blocked = "it moved" })), fakeDocker{}, "", "Stay on the current version* bbbbbbb(blocked)"},
	} {
		git.versions, r.Docker = tc.versions, tc.docker
		p := plan(t, r)
		if p.Versions == nil || versions(p) != tc.want || (p.Note == "") != (tc.note == "") || !strings.Contains(p.Note, tc.note) {
			t.Errorf("%s: %q, note %q", name, versions(p), p.Note)
		}
	}
	git.err = errors.New("github: HTTP 502")
	if _, err := r.Plan(ctx, "testing-shop"); err == nil {
		t.Error("git can't be read, and the plan does not say so")
	}
}

func TestAVersionWithoutImagesOfItsOwnIsNamedByItsCommit(t *testing.T) {
	list := []gitops.StackVersion{v("ccccccc", "shop:3", taken), v("bbbbbbb", "shop:3", taken)}
	if got := versionName(list, 1); got != "bbbbbbb" {
		t.Errorf("name = %q", got)
	}
}
