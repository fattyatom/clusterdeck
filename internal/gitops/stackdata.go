package gitops

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	// StackRequestFile asks the restore step of a stack for a backup. A stack
	// with this file in its folder has such a step.
	StackRequestFile = "restore-request.env"

	// longestBackup keeps a request from covering more than one run of a backup.
	longestBackup = 3 * time.Hour

	// BeforeUpdate asks for the copy made when To was replaced, not for a Backup.
	BeforeUpdate = "before-update"

	// copiesKept is less than the 30 days a restore step keeps its copies. Once
	// they are gone the oldest one left would be of a later version.
	copiesKept = 28 * 24 * time.Hour
)

// copied says when the data of a version was copied: as the next one, from at,
// was deployed. Only a version with a restore step makes a copy.
func copied(restores, nextRestores bool, at, now time.Time) bool {
	return restores && nextRestores && now.Sub(at) < copiesKept
}

// Backup names one by when it was taken, as "<start>/<end>" in whole seconds
// that cover all of it.
func Backup(start, end time.Time) string {
	if whole := end.Truncate(time.Second); whole.Before(end) {
		end = whole.Add(time.Second)
	}
	return start.UTC().Format(time.RFC3339) + "/" + end.UTC().Format(time.RFC3339)
}

func parseBackup(s string, now time.Time) (start, end string, err error) {
	start, end, _ = strings.Cut(s, "/")
	from, err1 := time.Parse(time.RFC3339, start)
	to, err2 := time.Parse(time.RFC3339, end)
	if err1 != nil || err2 != nil || Backup(from, to) != s || !from.Before(to) || to.Sub(from) > longestBackup || to.After(now.Add(time.Minute)) {
		return "", "", fmt.Errorf("%w: %q is not the time of a backup", ErrInvalid, s)
	}
	return start, end, nil
}

// request is the file that asks for the data. next is the version that replaced To.
func (r StackRequest) request(next commit, now time.Time) (string, error) {
	var which string
	if r.Backup == BeforeUpdate {
		which = "RESTORE_BEFORE_UPDATE=" + next.Commit.Committer.Date.UTC().Format(time.RFC3339)
	} else {
		start, end, err := parseBackup(r.Backup, now)
		if err != nil {
			return "", err
		}
		which = "RESTORE_AFTER=" + start + "\nRESTORE_BEFORE=" + end
	}
	now = now.UTC()
	return fmt.Sprintf("# Written by clusterdeck. The restore step carries out each request once.\nRESTORE_ID=%s\n%s\nRESTORE_REQUESTED_AT=%s\n",
		now.Format("20060102T150405Z"), which, now.Format(time.RFC3339)), nil
}

func (g *GitHub) hasRestoreStep(ctx context.Context, repo, dir, ref string) (bool, error) {
	files, _, err := g.contents(ctx, repo, dir, ref)
	if err != nil && !isStatus(err, http.StatusNotFound) {
		return false, err
	}
	return slices.ContainsFunc(files, func(e contentEntry) bool { return e.Name == StackRequestFile }), nil
}

// replacedBy is the version that replaced To, when its deployment copied the data.
func (g *GitHub) replacedBy(ctx context.Context, repo, dir string, r StackRequest, versions []commit, now time.Time) (commit, error) {
	i := slices.IndexFunc(versions, func(c commit) bool { return c.SHA == r.To })
	if i > 0 {
		next := versions[i-1]
		has, err := g.hasRestoreStep(ctx, repo, dir, next.SHA)
		if err != nil {
			return commit{}, err
		}
		if copied(true, has, next.Commit.Committer.Date, now) {
			return next, nil
		}
	}
	return commit{}, fmt.Errorf("%w: there is no copy of the data of %s from before it was updated", ErrInvalid, r.Name)
}

// keepRequest puts the request of the newest version, not the one from back
// then, into the files to go back to: that one would restore its backup again.
func (r StackRequest) keepRequest(files, head map[string]treeEntry) error {
	now, has := head[StackRequestFile]
	_, had := files[StackRequestFile]
	switch {
	case r.Backup != "" && !has:
		return fmt.Errorf("%w: %s has no %s, so nothing would restore its data", ErrUnsupported, r.Name, StackRequestFile)
	case r.Backup != "" && !had:
		return fmt.Errorf("%w: %s could not restore its data yet at %s; go back without the data", ErrUnsupported, r.Name, short(r.To))
	case has && had:
		files[StackRequestFile] = now
	}
	return nil
}

func (r StackRequest) describeData(dir string, next commit) string {
	if r.Backup == "" {
		return ""
	}
	start, _, _ := strings.Cut(r.Backup, "/")
	from := "its backup from " + start
	if r.Backup == BeforeUpdate {
		from = fmt.Sprintf("the copy from just before `%s` was deployed", short(next.SHA))
	}
	return fmt.Sprintf("### Data\n\n**Merging this replaces the data of %s** with %s. Everything written after that is lost.\n\n", r.Name, from) +
		fmt.Sprintf("`%s/%s` asks the stack's restore step to do it during the next deployment, while the app is stopped. The step saves the current data first. It ignores a request older than a day, so merge this within a day or ask again.\n\n", dir, StackRequestFile)
}
