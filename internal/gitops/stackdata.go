package gitops

import (
	"fmt"
	"strings"
	"time"
)

const (
	// StackRequestFile asks the restore step of a stack for a backup. A stack
	// with this file in its folder has such a step.
	StackRequestFile = "restore-request.env"

	// longestBackup keeps a request from covering more than one run of a backup.
	longestBackup = 3 * time.Hour
)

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

// request is the file that asks for the backup, and "" when none is asked for.
func (r StackRequest) request(now time.Time) (string, error) {
	if r.Backup == "" {
		return "", nil
	}
	start, end, err := parseBackup(r.Backup, now)
	if err != nil {
		return "", err
	}
	now = now.UTC()
	return fmt.Sprintf("# Written by clusterdeck. The restore step carries out each request once.\nRESTORE_ID=%s\nRESTORE_AFTER=%s\nRESTORE_BEFORE=%s\nRESTORE_REQUESTED_AT=%s\n",
		now.Format("20060102T150405Z"), start, end, now.Format(time.RFC3339)), nil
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

func (r StackRequest) describeData(dir string) string {
	if r.Backup == "" {
		return ""
	}
	start, _, _ := strings.Cut(r.Backup, "/")
	return fmt.Sprintf("### Data\n\n**Merging this replaces the data of %s** with its backup from %s. Everything written after that backup is lost.\n\n", r.Name, start) +
		fmt.Sprintf("`%s/%s` asks the stack's restore step to do it during the next deployment, while the app is stopped. The step saves the current data first. It ignores a request older than a day, so merge this within a day or ask again.\n\n", dir, StackRequestFile)
}
