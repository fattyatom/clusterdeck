package stack

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/fattyatom/clusterdeck/internal/doco"
	"github.com/fattyatom/clusterdeck/internal/gitops"
	"github.com/fattyatom/clusterdeck/internal/netfail"
	"github.com/fattyatom/clusterdeck/internal/platform"
)

// deployedWithin is how long doco-cd may take to deploy a commit. Until then the
// version before it can still be running.
const deployedWithin = 10 * time.Minute

var digest = regexp.MustCompile("@sha256:.*$")

// Plan lists what a stack can go back to, newest first, and what that does.
func (r *Rollbacks) Plan(ctx context.Context, name string) (platform.RollbackPlan, error) {
	p := platform.RollbackPlan{Title: "Roll back", Confirm: name, Versions: []platform.Version{}}
	if err := r.offered(ctx, name); err != nil {
		return p, err
	}
	deployed := ""
	// Without an answer from doco-cd only the mark of the running version is missing.
	if app, err := r.Docker.App(ctx, name); err == nil {
		deployed = app.Revision
	}
	list, err := r.Reader.StackVersions(ctx, r.From, name, deployed)
	if err != nil {
		return p, asked(err)
	}
	if len(list) == 0 {
		p.Note = "There is no version of " + name + " in git."
		return p, nil
	}
	p.From = list[0].Revision
	var backups []doco.Backup
	if list[0].Restores {
		backups, err = r.Docker.Backups(ctx, name)
		switch {
		case err != nil:
			backups = nil
			p.Note = "The backups could not be read: " + netfail.Text(err)
		case len(backups) == 0:
			p.Note = "doco-cd remembers no backup of this app. It forgets them when it restarts, so look again after the next one."
		}
	} else if len(list) == 1 {
		p.Note = "There is no earlier version of " + name + " in git."
	}
	if len(backups) > 0 {
		p.Versions = append(p.Versions, platform.Version{
			Name: "Stay on the current version", Title: "and only bring back the data", Merge: mergeText(""),
			Data: olderData(list, 0, backups),
		})
	}
	chosen := false
	for i, v := range list[1:] {
		out := platform.Version{
			ID: v.Revision, Name: short(v.Revision), Title: v.Title, At: &v.At, Images: images(v.Images),
			Note: note(v), Blocked: v.Blocked != "", Merge: mergeText(v.Review),
		}
		out.Chosen = !chosen && !out.Blocked
		chosen = chosen || out.Chosen
		out.Data = []platform.DataCopy{platform.KeepData(true)}
		if list[0].Restores && v.Restores {
			out.Data = append(out.Data, olderData(list, i+1, backups)...)
			out.Data[0].Chosen = v.CopiedAt == nil
		} else if list[0].Restores {
			out.DataNote = "That version can't restore a backup, so its data stays as it is."
		}
		p.Versions = append(p.Versions, out)
	}
	if !chosen && len(backups) > 0 {
		p.Versions[0].Chosen = true
	}
	return p, nil
}

// olderData are the copies the data can go back to together with the version at
// i, or alone when that is the current one.
func olderData(list []gitops.StackVersion, i int, backups []doco.Backup) []platform.DataCopy {
	var out []platform.DataCopy
	if v := list[i]; i > 0 && v.CopiedAt != nil {
		d := platform.OldData(gitops.BeforeUpdate, "From just before this version was updated", *v.CopiedAt, false)
		d.Version, d.Chosen = versionName(list, i), true
		out = append(out, d)
	}
	for _, b := range backups {
		d := platform.OldData(gitops.Backup(b.Start, b.End), "Backup", b.Start, i == 0)
		if from := versionAt(list, b.Start); from >= 0 {
			d.Version = versionName(list, from)
			if from < i {
				d.Warnings = append(d.Warnings, "This backup is from a newer version, "+d.Version+". The version you go back to may not be able to read it.")
			}
		}
		out = append(out, d)
	}
	return out
}

// versionAt is the version that ran at a time, or -1 when that is not certain.
func versionAt(list []gitops.StackVersion, at time.Time) int {
	i := slices.IndexFunc(list, func(v gitops.StackVersion) bool { return !v.At.After(at) })
	if i >= 0 && at.Sub(list[i].At) < deployedWithin {
		return -1
	}
	return i
}

// versionName is short: the images that not every version has, or else the commit.
func versionName(list []gitops.StackVersion, i int) string {
	own := slices.DeleteFunc(slices.Clone(list[i].Images), func(image string) bool {
		return !slices.ContainsFunc(list, func(v gitops.StackVersion) bool { return !slices.Contains(v.Images, image) })
	})
	if len(own) == 0 {
		return short(list[i].Revision)
	}
	return strings.Join(images(own), ", ")
}

func images(list []string) []string {
	out := make([]string, len(list))
	for i, image := range list {
		out[i] = digest.ReplaceAllString(image, "")
	}
	return out
}

func short(revision string) string { return revision[:min(7, len(revision))] }

func note(v gitops.StackVersion) string {
	switch {
	case v.Blocked != "":
		return "can't be rolled back to: " + v.Blocked
	case v.Running:
		return "running now"
	}
	return ""
}

// mergeText says what happens in git once a rollback is confirmed.
func mergeText(review string) string {
	if review != "" {
		return "clusterdeck opens a pull request and leaves it for you to merge: " + review + "."
	}
	return "clusterdeck opens a pull request in git and merges it right away, unless files the app uses outside its folder changed too. doco-cd then applies it."
}
