package release

import (
	"context"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/fattyatom/clusterdeck/internal/kube"
)

type BackupState string

const (
	// BackupSaved: File holds the data as it was before this release.
	BackupSaved BackupState = "saved"
	// BackupNotNeeded: the hook ran and saw no new image or configuration.
	BackupNotNeeded BackupState = "not-needed"
	// BackupReplaced: this release restored data; File holds what it replaced.
	BackupReplaced BackupState = "replaced"
	BackupFailed   BackupState = "failed"
	BackupNoHook   BackupState = "no-hook"
	BackupUnknown  BackupState = "unknown"
)

const (
	EventBackedUp = "backed-up"
	EventRestored = "data-restored"
)

const hookWindow = 24 * time.Hour

// Backup is what the app's backup hook did in this release's sync.
type Backup struct {
	State   BackupState `json:"state"`
	File    string      `json:"file,omitempty"`
	TakenAt time.Time   `json:"takenAt,omitzero"`
	// ReadFor is the sync whose hook was read after it had ended.
	ReadFor time.Time `json:"readFor,omitzero"`
}

// Restored says which snapshot this release's data was put back from.
type Restored struct {
	At       time.Time `json:"at"`
	Snapshot string    `json:"snapshot"`
}

type Cluster interface {
	HookRun(ctx context.Context, namespace, job string) (*kube.HookRun, error)
	CheckActions(namespace string) error
}

const stampLayout = "20060102T150405Z"

var dumpStamp = regexp.MustCompile(`^release-[0-9a-f]+-(\d{8}T\d{6}Z)\.`)

func takenAt(file string) time.Time {
	m := dumpStamp.FindStringSubmatch(path.Base(file))
	if m == nil {
		return time.Time{}
	}
	at, _ := time.Parse(stampLayout, m[1])
	return at
}

// hookLine returns the fields of the hook's last line that starts with word.
func hookLine(lines []string, word string) map[string]string {
	var out map[string]string
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != word {
			continue
		}
		out = map[string]string{}
		for _, f := range fields[1:] {
			key, value, _ := strings.Cut(f, "=")
			out[key] = value
		}
	}
	return out
}

func noChange(later bool) BackupState {
	if later {
		return BackupUnknown
	}
	return BackupNotNeeded
}

func (r *Release) backupFrom(run *kube.HookRun) Backup {
	if run == nil {
		return Backup{State: BackupNoHook}
	}
	if run.Created.Before(r.LastSyncAt.Truncate(time.Second)) {
		return Backup{State: BackupUnknown}
	}
	line := hookLine(run.Lines, "clusterdeck.snapshot")
	file := line["file"]
	// What a later sync saw says nothing about the first one, which may have changed data already.
	later := r.Backup == nil && r.LastSyncAt.After(r.StartedAt)
	switch {
	case later && (run.Failed || line["kind"] == "release"):
		return Backup{State: BackupUnknown}
	case run.Failed:
		return Backup{State: BackupFailed}
	}
	if _, none := line["none"]; none {
		return Backup{State: noChange(later)}
	}
	switch line["kind"] {
	case "pre-restore":
		return Backup{State: BackupReplaced, File: file, TakenAt: run.Created}
	case "release", "existing":
		at := takenAt(file)
		if at.IsZero() {
			return Backup{State: BackupUnknown}
		}
		// The hook names an earlier release's dump when this one changes no image or configuration.
		if line["kind"] == "existing" && at.Before(r.StartedAt.Truncate(time.Second)) {
			return Backup{State: noChange(later)}
		}
		return Backup{State: BackupSaved, File: file, TakenAt: at}
	}
	return Backup{State: BackupUnknown}
}

// readHooks records the snapshot each new release's sync took. The Job lives
// until the next sync replaces it, so a restart loses nothing.
func (r *Recorder) readHooks(ctx context.Context, now time.Time, owned map[string]kube.ArgoApplication, lists map[string][]Release, n *notices) {
	if r.Cluster == nil {
		return
	}
	for name, list := range lists {
		a, ok := owned[name]
		if !ok || len(list) == 0 || a.Destination == "" {
			continue
		}
		rel := &list[len(list)-1]
		if now.Sub(rel.LastSyncAt) > hookWindow || rel.Backup != nil && rel.Backup.ReadFor.Equal(rel.LastSyncAt) {
			continue
		}
		run, err := r.Cluster.HookRun(ctx, a.Destination, kube.BackupHookJob)
		if err != nil {
			n.add("a release's backup could not be read: " + err.Error())
			continue
		}
		over := !rel.State.Active()
		if run != nil && !run.Done || !over && (run == nil || run.Created.Before(rel.LastSyncAt.Truncate(time.Second))) {
			continue
		}
		rel.noteBackup(rel.backupFrom(run), now)
		if rel.Backup.State == BackupReplaced {
			if err := r.readRestore(ctx, now, a.Destination, list); err != nil {
				n.add("a restore's result could not be read: " + err.Error())
				continue
			}
		}
		if over {
			rel.Backup.ReadFor = rel.LastSyncAt
		}
	}
}

// noteBackup keeps the first answer: a later sync of the same release may
// already see data the release changed.
func (r *Release) noteBackup(b Backup, now time.Time) {
	// Only a failed backup stopped the sync, so only then does the next one still see the old data.
	if r.Backup != nil && (r.Backup.State != BackupFailed || b.State == BackupUnknown || b.State == BackupNoHook) {
		return
	}
	if b.File != "" {
		detail := "data before this release saved in " + b.File
		if b.State == BackupReplaced {
			detail = "data before the restore saved in " + b.File
		}
		r.addEvent(Event{At: now, State: EventBackedUp, Actor: ActorClusterdeck, Detail: detail})
	}
	r.Backup = &b
}

func (r *Recorder) readRestore(ctx context.Context, now time.Time, namespace string, list []Release) error {
	current := &list[len(list)-1]
	run, err := r.Cluster.HookRun(ctx, namespace, kube.RestoreHookJob)
	if err != nil || run == nil || !run.Done || run.Created.Before(current.LastSyncAt.Truncate(time.Second)) {
		return err
	}
	line := hookLine(run.Lines, "clusterdeck.restored")
	for i := range list {
		if rel := &list[i]; line != nil && rel.ID == line["releaseId"] && rel.Restored == nil {
			rel.Restored = &Restored{At: run.Created, Snapshot: line["snapshot"]}
			current.addEvent(Event{At: now, State: EventRestored, Actor: ActorClusterdeck, Detail: "data put back from " + line["snapshot"]})
		}
	}
	return nil
}
