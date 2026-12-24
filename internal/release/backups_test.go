package release

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/kube"
)

type fakeCluster struct {
	jobs   map[string]*kube.HookRun
	err    map[string]error
	denied error
	asked  []string
}

func (f *fakeCluster) HookRun(_ context.Context, ns, job string) (*kube.HookRun, error) {
	f.asked = append(f.asked, ns+"/"+job)
	return f.jobs[job], f.err[job]
}

func (f *fakeCluster) CheckActions(ns string) error {
	f.asked = append(f.asked, "may act in "+ns)
	return f.denied
}

func (f *fakeCluster) backup(ago time.Duration, lines ...string) {
	f.jobs[kube.BackupHookJob] = &kube.HookRun{Created: now.Add(-ago), Done: true, Lines: lines}
}

func dump(at time.Time) string {
	return "/backups/testing/shop/pre-release/release-0123456789ab-" + at.UTC().Format(stampLayout) + ".sql.gz"
}

func snapshotLine(file, kind string) string {
	return "clusterdeck.snapshot file=" + file + " fingerprint=0123456789ab kind=" + kind
}

func hookedRecorder(t *testing.T) (*checked, *fakeCluster) {
	t.Helper()
	c := checkedRecorder(t)
	c.Checker = nil
	f := &fakeCluster{jobs: map[string]*kube.HookRun{}, err: map[string]error{}}
	c.Cluster = f
	return c, f
}

// The release of hookedRecorder started two minutes ago and ended one minute ago.
func TestABackupIsReadFromTheHook(t *testing.T) {
	fresh, old := dump(now.Add(-110*time.Second)), dump(now.Add(-time.Hour))
	for name, tc := range map[string]struct {
		run  *kube.HookRun
		want Backup
	}{
		"saved":                    {&kube.HookRun{Lines: []string{"noise", snapshotLine(fresh, "release")}}, Backup{State: BackupSaved, File: fresh, TakenAt: now.Add(-110 * time.Second)}},
		"saved by an earlier try":  {&kube.HookRun{Lines: []string{snapshotLine(fresh, "existing")}}, Backup{State: BackupSaved, File: fresh, TakenAt: now.Add(-110 * time.Second)}},
		"the last release's dump":  {&kube.HookRun{Lines: []string{snapshotLine(old, "existing")}}, Backup{State: BackupNotNeeded}},
		"saved, by a clock behind": {&kube.HookRun{Lines: []string{snapshotLine(old, "release")}}, Backup{State: BackupSaved, File: old, TakenAt: now.Add(-time.Hour)}},
		"nothing to save":          {&kube.HookRun{Lines: []string{"clusterdeck.snapshot none fingerprint=0123456789ab"}}, Backup{State: BackupNotNeeded}},
		"before a restore":         {&kube.HookRun{Lines: []string{snapshotLine("/backups/testing/shop/pre-release/restore-x.sql.gz", "pre-restore")}}, Backup{State: BackupReplaced, File: "/backups/testing/shop/pre-release/restore-x.sql.gz", TakenAt: now.Add(-115 * time.Second)}},
		"failed":                   {&kube.HookRun{Failed: true}, Backup{State: BackupFailed}},
		"said nothing":             {&kube.HookRun{Lines: []string{"clusterdeck.snapshot"}}, Backup{State: BackupUnknown}},
		"a kind not known":         {&kube.HookRun{Lines: []string{snapshotLine(fresh, "weekly")}}, Backup{State: BackupUnknown}},
		"a file without a time":    {&kube.HookRun{Lines: []string{snapshotLine("/backups/x.gz", "release")}}, Backup{State: BackupUnknown}},
		"the run of an older sync": {&kube.HookRun{Created: now.Add(-time.Hour), Lines: []string{snapshotLine(old, "release")}}, Backup{State: BackupUnknown}},
		"no hook":                  {nil, Backup{State: BackupNoHook}},
	} {
		t.Run(name, func(t *testing.T) {
			c, f := hookedRecorder(t)
			if tc.run != nil {
				tc.run.Done = true
				if tc.run.Created.IsZero() {
					tc.run.Created = now.Add(-115 * time.Second)
				}
				f.jobs[kube.BackupHookJob] = tc.run
			}
			c.Pass(ctx)
			r := c.latest(t)
			tc.want.ReadFor = r.LastSyncAt
			if r.Backup == nil || r.Backup.State != tc.want.State || r.Backup.File != tc.want.File || !r.Backup.TakenAt.Equal(tc.want.TakenAt) || !r.Backup.ReadFor.Equal(tc.want.ReadFor) {
				t.Fatalf("backup = %+v, want %+v", r.Backup, tc.want)
			}
			if said := strings.Contains(states(r), EventBackedUp); said != (tc.want.File != "") {
				t.Fatalf("events = %s", states(r))
			}
			asked := len(f.asked)
			c.Pass(ctx)
			if len(f.asked) != asked {
				t.Fatal("read again although nothing synced since")
			}
		})
	}
}

func TestABackupIsShownWhileTheReleaseRollsOut(t *testing.T) {
	c, f := hookedRecorder(t)
	c.argo.apps[0].Operation = running(rev1)
	c.Pass(ctx)
	if r := c.latest(t); r.Backup != nil {
		t.Fatalf("no hook yet, but backup = %+v", r.Backup)
	}
	f.jobs[kube.BackupHookJob] = &kube.HookRun{Created: now.Add(-time.Hour), Done: true}
	c.Pass(ctx)
	if r := c.latest(t); r.Backup != nil {
		t.Fatalf("an older sync's hook gave %+v", r.Backup)
	}
	f.jobs[kube.BackupHookJob] = &kube.HookRun{Created: now.Add(-30 * time.Second)}
	c.Pass(ctx)
	if r := c.latest(t); r.Backup != nil {
		t.Fatalf("a running hook gave %+v", r.Backup)
	}
	f.backup(30*time.Second, snapshotLine(dump(now.Add(-20*time.Second)), "release"))
	c.Pass(ctx)
	r := c.latest(t)
	if r.State != StateRollingOut || r.Backup == nil || r.Backup.State != BackupSaved || !r.Backup.ReadFor.IsZero() {
		t.Fatalf("state %s, backup = %+v", r.State, r.Backup)
	}
}

func TestALaterSyncNeverHidesTheFirstSnapshot(t *testing.T) {
	c, f := hookedRecorder(t)
	first := dump(now.Add(-110 * time.Second))
	f.backup(115*time.Second, snapshotLine(first, "release"))
	c.Pass(ctx)
	for _, line := range []string{snapshotLine(dump(now.Add(5*time.Minute)), "release"), "clusterdeck.snapshot none fingerprint=0", "?"} {
		c.clock = c.clock.Add(10 * time.Minute)
		started, finished := c.clock.Add(-5*time.Minute), c.clock.Add(-4*time.Minute)
		c.argo.apps[0].Operation = &kube.ArgoOperation{Phase: "Succeeded", Revision: rev1, StartedAt: &started, FinishedAt: &finished}
		f.jobs[kube.BackupHookJob] = &kube.HookRun{Created: started, Done: true, Lines: []string{line}}
		c.Pass(ctx)
		if r := c.latest(t); r.Backup.State != BackupSaved || r.Backup.File != first || !r.Backup.ReadFor.Equal(started) {
			t.Fatalf("after %q: %+v", line, r.Backup)
		}
	}
}

func TestALaterSyncOnlyKnowsTheFirstOnesDump(t *testing.T) {
	first := dump(now.Add(-50 * time.Minute))
	for line, want := range map[string]BackupState{
		"failed":                        BackupUnknown,
		snapshotLine(first, "existing"): BackupSaved,
		snapshotLine(dump(now.Add(-100*time.Second)), "release"): BackupUnknown,
		snapshotLine(dump(now.Add(-2*time.Hour)), "existing"):    BackupUnknown,
		"clusterdeck.snapshot none fingerprint=0123456789ab":     BackupUnknown,
	} {
		c, f := hookedRecorder(t)
		if err := c.Store.Save(ctx, c.Namespace, rel(rev1, StateFailed, time.Hour, &Merge{SHA: sha1}), nil); err != nil {
			t.Fatal(err)
		}
		f.backup(115*time.Second, line)
		f.jobs[kube.BackupHookJob].Failed = line == "failed"
		c.Pass(ctx)
		if r := c.latest(t); r.Backup == nil || r.Backup.State != want {
			t.Errorf("%s: %+v, want %s", line, r.Backup, want)
		}
	}
}

func TestNoteBackupKeepsWhatIsKnown(t *testing.T) {
	for _, tc := range []struct{ had, got, want BackupState }{
		{BackupNotNeeded, BackupUnknown, BackupNotNeeded},
		{BackupNotNeeded, BackupSaved, BackupNotNeeded},
		{BackupFailed, BackupUnknown, BackupFailed},
		{BackupFailed, BackupNoHook, BackupFailed},
		{BackupFailed, BackupSaved, BackupSaved},
		{BackupFailed, BackupNotNeeded, BackupNotNeeded},
		{BackupUnknown, BackupSaved, BackupUnknown},
		{BackupUnknown, BackupNotNeeded, BackupUnknown},
		{BackupNoHook, BackupFailed, BackupNoHook},
	} {
		r := Release{Backup: &Backup{State: tc.had}}
		r.noteBackup(Backup{State: tc.got}, now)
		if r.Backup.State != tc.want {
			t.Errorf("%s then %s = %s, want %s", tc.had, tc.got, r.Backup.State, tc.want)
		}
	}
}

func TestAnUnreadableHookIsANoticeAndIsReadAgain(t *testing.T) {
	c, f := hookedRecorder(t)
	f.err[kube.BackupHookJob] = errors.New("no logs")
	c.Pass(ctx)
	if l := c.Releases([]string{"shop-testing"}); len(l.Notices) != 1 || !strings.Contains(l.Notices[0], "no logs") || l.Releases[0].Backup != nil {
		t.Fatalf("notices %v, backup %+v", l.Notices, l.Releases[0].Backup)
	}
	delete(f.err, kube.BackupHookJob)
	c.Pass(ctx)
	if r := c.latest(t); r.Backup == nil || r.Backup.State != BackupNoHook {
		t.Fatalf("backup = %+v", r.Backup)
	}
}

func TestAnOldReleaseIsNotAskedAbout(t *testing.T) {
	c, f := hookedRecorder(t)
	c.argo.apps[0].Operation = ended("Succeeded", rev1, hookWindow)
	c.Pass(ctx)
	if len(f.asked) != 0 || c.latest(t).Backup != nil {
		t.Fatalf("asked %v", f.asked)
	}
}

func restoringRecorder(t *testing.T) (*checked, *fakeCluster) {
	c, f := hookedRecorder(t)
	old := rel(rev2, StateReverted, time.Hour, &Merge{SHA: sha2, PR: 7})
	old.Backup = &Backup{State: BackupSaved, File: dump(now.Add(-time.Hour))}
	if err := c.Store.Save(ctx, c.Namespace, old, nil); err != nil {
		t.Fatal(err)
	}
	f.backup(115*time.Second, snapshotLine("/backups/testing/shop/pre-release/restore-"+old.ID+".sql.gz", "pre-restore"))
	return c, f
}

func TestARestoreIsRecordedOnTheReleaseItUndid(t *testing.T) {
	c, f := restoringRecorder(t)
	line := "clusterdeck.restored releaseId=testing-shop-2222222 snapshot=/backups/testing/shop/a.gz"
	f.jobs[kube.RestoreHookJob] = &kube.HookRun{Created: now.Add(-100 * time.Second), Done: true, Lines: []string{line}}
	c.Pass(ctx)
	list := c.Releases([]string{"shop-testing"}).Releases
	if r := list[1].Restored; r == nil || r.Snapshot != "/backups/testing/shop/a.gz" || !r.At.Equal(now.Add(-100*time.Second)) {
		t.Fatalf("restored = %+v", r)
	}
	if list[0].Restored != nil || !strings.Contains(states(list[0].Release), EventBackedUp+" "+EventRestored) {
		t.Fatalf("the restoring release: %+v, %s", list[0].Restored, states(list[0].Release))
	}
}

func TestARestoreThatDidNotFinishIsNotRecorded(t *testing.T) {
	line := []string{"clusterdeck.restored releaseId=testing-shop-2222222 snapshot=/a"}
	for name, run := range map[string]*kube.HookRun{
		"no job":       nil,
		"running":      {Created: now, Lines: line},
		"older sync":   {Created: now.Add(-time.Hour), Done: true, Lines: line},
		"failed":       {Created: now, Done: true, Failed: true},
		"another one":  {Created: now, Done: true, Lines: []string{"clusterdeck.restored releaseId=testing-shop-9999999 snapshot=/a"}},
		"nothing said": {Created: now, Done: true, Lines: []string{"ok"}},
	} {
		c, f := restoringRecorder(t)
		f.jobs[kube.RestoreHookJob] = run
		c.Pass(ctx)
		if r := c.Releases([]string{"shop-testing"}).Releases[1]; r.Restored != nil {
			t.Errorf("%s: restored = %+v", name, r.Restored)
		}
	}
	c, f := restoringRecorder(t)
	f.err[kube.RestoreHookJob] = errors.New("no restore log")
	c.Pass(ctx)
	if l := c.Releases([]string{"shop-testing"}); len(l.Notices) != 1 || !strings.Contains(l.Notices[0], "no restore log") || !l.Releases[0].Backup.ReadFor.IsZero() {
		t.Fatalf("notices = %v, backup %+v", l.Notices, l.Releases[0].Backup)
	}
}

func TestAReleaseAppliedAgainLaterForgetsItsOldBackup(t *testing.T) {
	first := rel(rev1, StateReverted, 2*time.Hour, nil)
	first.Backup, first.Restored = &Backup{State: BackupSaved, File: "x"}, &Restored{}
	list := Observe(shopTesting(ended("Succeeded", rev1, time.Minute), "Healthy"), []Release{first, rel(rev2, StateApplied, time.Hour, nil)}, now)
	if r := list[1]; r.Revision != rev1 || r.Backup != nil || r.Restored != nil {
		t.Fatalf("%+v", r)
	}
}
